package client

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Client is the eNom API client.
type Client struct {
	BaseURL    string
	UID        string
	PW         string
	HTTPClient *http.Client
}

// NewClient creates a new eNom API client.
func NewClient(baseURL, uid, pw string) *Client {
	return &Client{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		UID:        uid,
		PW:         pw,
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// ---------------------------------------------------------------------------
// XML response types
// ---------------------------------------------------------------------------

// interfaceResponse is the top-level XML response from the eNom API.
// GetDNS returns nameservers as repeated <dns> child elements.
type interfaceResponse struct {
	XMLName  xml.Name `xml:"interface-response"`
	ErrCount int      `xml:"ErrCount"`
	Err1     string   `xml:"errors>Err1"`
	Err1Top  string   `xml:"Err1"`
	RRPCode  string   `xml:"RRPCode"`
	RRPText  string   `xml:"RRPText"`
	DNS      []string `xml:"dns"`

	// Registered name servers (host objects).
	NsSuccess          string `xml:"NsSuccess"`
	NsCheckSuccess     string `xml:"NsCheckSuccess"`
	RegisterNameserver struct {
		NsSuccess string `xml:"NsSuccess"`
	} `xml:"RegisterNameserver"`
	CheckNsStatus struct {
		Name      string   `xml:"name"`
		IPAddress []string `xml:"ipaddress"`
	} `xml:"CheckNsStatus"`
}

// APIError is an error answer from the eNom API. RRPCode is the registry's result code when eNom passed one on
// (e.g. "545" = object does not exist).
type APIError struct {
	RRPCode string
	Message string
}

func (e *APIError) Error() string {
	if e.RRPCode != "" {
		return fmt.Sprintf("eNom API error: %s (RRP code %s)", e.Message, e.RRPCode)
	}
	return "eNom API error: " + e.Message
}

// IsNotFound reports whether err is the registry's "object does not exist" answer.
func IsNotFound(err error) bool {
	var e *APIError
	return errors.As(err, &e) && (e.RRPCode == "545" || strings.Contains(strings.ToLower(e.Message), "does not exist"))
}

// IsLocked reports whether err is eNom refusing a change because the domain is locked (registrar lock or eNom's
// name-locking "magic folder"). Unlock the domain at eNom, apply, then lock it again.
func IsLocked(err error) bool {
	var e *APIError
	return errors.As(err, &e) && strings.Contains(strings.ToLower(e.Message), "access control")
}

// ---------------------------------------------------------------------------
// Helper utilities
// ---------------------------------------------------------------------------

// splitDomain splits a domain name like "fileblaze.com" into SLD="fileblaze" and
// TLD="com", or "example.co.uk" into SLD="example" and TLD="co.uk".
// Everything after the first dot is treated as the TLD.
func splitDomain(domain string) (sld, tld string, err error) {
	idx := strings.Index(domain, ".")
	if idx < 1 || idx == len(domain)-1 {
		return "", "", fmt.Errorf("invalid domain name %q: expected at least one dot", domain)
	}
	return domain[:idx], domain[idx+1:], nil
}

// authParams returns the base query parameters required on every eNom API call.
func (c *Client) authParams() url.Values {
	params := url.Values{}
	params.Set("uid", c.UID)
	params.Set("pw", c.PW)
	params.Set("responsetype", "xml")
	return params
}

// debugHTTP reports whether ENOM_DEBUG_HTTP is set, enabling verbose
// request/response logging to stderr. The password is always redacted.
func debugHTTP() bool {
	return os.Getenv("ENOM_DEBUG_HTTP") != ""
}

func (c *Client) redact(s string) string {
	if c.PW == "" {
		return s
	}
	return strings.ReplaceAll(s, c.PW, "[redacted]")
}

// doRequest performs a GET request to the eNom API and decodes the XML response.
func (c *Client) doRequest(params url.Values) (*interfaceResponse, error) {
	reqURL := c.BaseURL + "?" + params.Encode()
	if debugHTTP() {
		fmt.Fprintf(os.Stderr, "ENOM_DEBUG_HTTP: GET %s\n", c.redact(reqURL))
	}

	resp, err := c.HTTPClient.Get(reqURL)
	if err != nil {
		if debugHTTP() {
			fmt.Fprintf(os.Stderr, "ENOM_DEBUG_HTTP: request failed: %v\n", err)
		}
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()
	if debugHTTP() {
		fmt.Fprintf(os.Stderr, "ENOM_DEBUG_HTTP: response status=%s\n", resp.Status)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}
	if debugHTTP() {
		fmt.Fprintf(os.Stderr, "ENOM_DEBUG_HTTP: response body=%q\n", c.redact(string(body)))
	}

	var result interfaceResponse
	if err := xml.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("parsing XML response: %w (body: %s)", err, string(body))
	}

	if result.ErrCount > 0 {
		msg := result.Err1
		if msg == "" {
			msg = result.Err1Top
		}
		if msg == "" {
			msg = fmt.Sprintf("eNom API returned %d error(s)", result.ErrCount)
		}
		return &result, &APIError{RRPCode: result.RRPCode, Message: msg}
	}

	return &result, nil
}

// ---------------------------------------------------------------------------
// GetNameservers
// ---------------------------------------------------------------------------

// GetNameservers fetches the current nameservers for the given domain name
// using the eNom GetDNS command.
func (c *Client) GetNameservers(domain string) ([]string, error) {
	sld, tld, err := splitDomain(domain)
	if err != nil {
		return nil, err
	}

	params := c.authParams()
	params.Set("command", "GetDNS")
	params.Set("SLD", sld)
	params.Set("TLD", tld)

	result, err := c.doRequest(params)
	if err != nil {
		return nil, err
	}

	var nameservers []string
	for _, v := range result.DNS {
		if v != "" {
			nameservers = append(nameservers, v)
		}
	}
	return nameservers, nil
}

// ---------------------------------------------------------------------------
// ModifyNameservers
// ---------------------------------------------------------------------------

// ModifyNameservers updates the nameservers for the given domain name.
func (c *Client) ModifyNameservers(domain string, nameservers []string) error {
	sld, tld, err := splitDomain(domain)
	if err != nil {
		return err
	}

	params := c.authParams()
	params.Set("command", "ModifyNS")
	params.Set("SLD", sld)
	params.Set("TLD", tld)

	for i, ns := range nameservers {
		params.Set(fmt.Sprintf("NS%d", i+1), ns)
	}

	_, err = c.doRequest(params)
	return err
}

// ---------------------------------------------------------------------------
// Registered name servers (host objects, "glue")
// ---------------------------------------------------------------------------

// NameServer is a name server registered at the registry under a domain in this account.
type NameServer struct {
	Name string
	IPs  []string
}

// GetNameServer reads a registered name server with CheckNSStatus. A name server that does not exist gives an error
// for which IsNotFound is true.
func (c *Client) GetNameServer(name string) (*NameServer, error) {
	params := c.authParams()
	params.Set("command", "CheckNSStatus")
	params.Set("CheckNSName", name)
	result, err := c.doRequest(params)
	if err != nil {
		return nil, err
	}
	if result.NsCheckSuccess != "1" || result.CheckNsStatus.Name == "" {
		return nil, &APIError{RRPCode: result.RRPCode, Message: "CheckNSStatus did not return the name server " + name}
	}
	ns := &NameServer{Name: strings.ToLower(result.CheckNsStatus.Name)}
	for _, ip := range result.CheckNsStatus.IPAddress {
		if ip = strings.TrimSpace(ip); ip != "" {
			ns.IPs = append(ns.IPs, ip)
		}
	}
	return ns, nil
}

// RegisterNameServer registers name (a full host name under a domain in this account) with one IP address.
func (c *Client) RegisterNameServer(name, ip string) error {
	params := c.authParams()
	params.Set("command", "RegisterNameServer")
	params.Set("Add", "true")
	params.Set("NSName", name)
	params.Set("IP", ip)
	result, err := c.doRequest(params)
	if err != nil {
		return err
	}
	if result.RegisterNameserver.NsSuccess != "1" && result.NsSuccess != "1" {
		return &APIError{RRPCode: result.RRPCode, Message: "RegisterNameServer did not report success for " + name}
	}
	return nil
}

// UpdateNameServer changes a registered name server's IP address from oldIP to newIP.
func (c *Client) UpdateNameServer(name, oldIP, newIP string) error {
	params := c.authParams()
	params.Set("command", "UpdateNameServer")
	params.Set("NS", name)
	params.Set("OldIP", oldIP)
	params.Set("NewIP", newIP)
	result, err := c.doRequest(params)
	if err != nil {
		return err
	}
	if result.RegisterNameserver.NsSuccess != "1" && result.NsSuccess != "1" {
		return &APIError{RRPCode: result.RRPCode, Message: "UpdateNameServer did not report success for " + name}
	}
	return nil
}

// DeleteNameServer deletes a registered name server. The registry refuses while any domain still uses it.
func (c *Client) DeleteNameServer(name string) error {
	params := c.authParams()
	params.Set("command", "DeleteNameServer")
	params.Set("NS", name)
	result, err := c.doRequest(params)
	if err != nil {
		return err
	}
	if result.RegisterNameserver.NsSuccess != "1" && result.NsSuccess != "1" {
		return &APIError{RRPCode: result.RRPCode, Message: "DeleteNameServer did not report success for " + name}
	}
	return nil
}
