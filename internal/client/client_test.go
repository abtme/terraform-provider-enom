package client

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// Answers as the live eNom API gave them (2026-11-28, trimmed), or as eNom's docs show them.
const (
	checkOK = `<?xml version="1.0" encoding="utf-8"?><interface-response><NsCheckSuccess>1</NsCheckSuccess>
<CheckNsStatus><ipaddress>46.225.132.21</ipaddress><name>ns1.hosttools.net</name><status>ok</status></CheckNsStatus>
<RRPCode>200</RRPCode><RRPText>Command completed successfully</RRPText><Command>CHECKNSSTATUS</Command>
<ErrCount>0</ErrCount><Done>true</Done></interface-response>`
	checkMissing = `<?xml version="1.0" encoding="utf-8"?><interface-response><RRPCode>545</RRPCode>
<RRPText>Object does not exist; Host not found</RRPText><Command>CHECKNSSTATUS</Command><ErrCount>1</ErrCount>
<errors><Err1>Error 545 - Name server does not exist</Err1></errors><Done>true</Done></interface-response>`
	locked = `<?xml version="1.0" encoding="utf-8"?><interface-response><NsSuccess>0</NsSuccess>
<Command>DELETENAMESERVER</Command><ErrCount>1</ErrCount>
<errors><Err1>Access Control Violation - Name Locking Magic Folder Conflict</Err1></errors>
<Done>true</Done></interface-response>`
	registerOK = `<interface-response><RegisterNameserver><NS>ns1.example.net</NS><IP>192.0.2.1</IP>
<NsSuccess>1</NsSuccess></RegisterNameserver><RRPCode>200</RRPCode><Command>REGISTERNAMESERVER</Command>
<ErrCount>0</ErrCount><Done>true</Done></interface-response>`
	updateOK = `<interface-response><RegisterNameserver><NsSuccess>1</NsSuccess></RegisterNameserver>
<RRPCode>200</RRPCode><Command>UPDATENAMESERVER</Command><ErrCount>0</ErrCount><Done>true</Done></interface-response>`
	deleteOK = `<interface-response><NsSuccess>1</NsSuccess><RRPCode>200</RRPCode><Command>DELETENAMESERVER</Command>
<ErrCount>0</ErrCount><Done>true</Done></interface-response>`
)

func fake(t *testing.T, body string, got *url.Values) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = r.URL.Query()
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "user", "secret")
}

func TestGetNameServer(t *testing.T) {
	var q url.Values
	ns, err := fake(t, checkOK, &q).GetNameServer("ns1.hosttools.net")
	if err != nil {
		t.Fatal(err)
	}
	if q.Get("command") != "CheckNSStatus" || q.Get("CheckNSName") != "ns1.hosttools.net" {
		t.Errorf("query = %v", q)
	}
	if ns.Name != "ns1.hosttools.net" || len(ns.IPs) != 1 || ns.IPs[0] != "46.225.132.21" {
		t.Errorf("got %+v", ns)
	}
}

func TestGetNameServerMissing(t *testing.T) {
	var q url.Values
	_, err := fake(t, checkMissing, &q).GetNameServer("ns9.hosttools.net")
	if !IsNotFound(err) {
		t.Fatalf("IsNotFound(%v) = false", err)
	}
	if IsLocked(err) {
		t.Error("a missing name server is not a lock")
	}
}

func TestLockedAnswer(t *testing.T) {
	var q url.Values
	err := fake(t, locked, &q).DeleteNameServer("ns9.hosttools.net")
	if !IsLocked(err) || IsNotFound(err) {
		t.Fatalf("err = %v: want locked, not not-found", err)
	}
	if q.Get("NS") != "ns9.hosttools.net" {
		t.Errorf("query = %v", q)
	}
}

func TestRegisterUpdateDelete(t *testing.T) {
	var q url.Values
	if err := fake(t, registerOK, &q).RegisterNameServer("ns1.example.net", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	if q.Get("command") != "RegisterNameServer" || q.Get("Add") != "true" || q.Get("NSName") != "ns1.example.net" || q.Get("IP") != "192.0.2.1" {
		t.Errorf("register query = %v", q)
	}
	if err := fake(t, updateOK, &q).UpdateNameServer("ns1.example.net", "192.0.2.1", "192.0.2.2"); err != nil {
		t.Fatal(err)
	}
	if q.Get("command") != "UpdateNameServer" || q.Get("NS") != "ns1.example.net" || q.Get("OldIP") != "192.0.2.1" || q.Get("NewIP") != "192.0.2.2" {
		t.Errorf("update query = %v", q)
	}
	if err := fake(t, deleteOK, &q).DeleteNameServer("ns1.example.net"); err != nil {
		t.Fatal(err)
	}
	// A success flag missing from an otherwise clean answer is an error, not a silent success.
	if err := fake(t, `<interface-response><ErrCount>0</ErrCount></interface-response>`, &q).RegisterNameServer("ns1.example.net", "192.0.2.1"); err == nil {
		t.Error("register without NsSuccess=1 should fail")
	}
}
