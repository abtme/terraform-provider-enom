package provider

import (
	"context"
	"fmt"
	"net/netip"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/abtme/terraform-provider-enom/internal/client"
)

var _ resource.Resource = &RegisteredNameserverResource{}
var _ resource.ResourceWithImportState = &RegisteredNameserverResource{}
var _ resource.ResourceWithValidateConfig = &RegisteredNameserverResource{}

// nameServerAPI is the part of the eNom client this resource uses (an interface so tests can fake it).
type nameServerAPI interface {
	GetNameServer(name string) (*client.NameServer, error)
	RegisterNameServer(name, ip string) error
	UpdateNameServer(name, oldIP, newIP string) error
	DeleteNameServer(name string) error
}

type RegisteredNameserverResource struct {
	client nameServerAPI
}

type RegisteredNameserverModel struct {
	ID   types.String `tfsdk:"id"`
	Name types.String `tfsdk:"name"`
	IP   types.String `tfsdk:"ip"`
}

func NewRegisteredNameserverResource() resource.Resource {
	return &RegisteredNameserverResource{}
}

func (r *RegisteredNameserverResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_registered_nameserver"
}

func (r *RegisteredNameserverResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A name server registered at the registry (a host object, often called glue) under a domain " +
			"in this eNom account, e.g. ns1.example.net with its IP address. Needed before .com/.net domains can use " +
			"a name server under a .com/.net domain, and for in-domain name servers. eNom refuses changes while the " +
			"domain is locked: unlock it at eNom, apply, then lock it again.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The name server's host name, lower case.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Required: true,
				Description: "Full host name of the name server, e.g. \"ns1.example.net\". Its domain must be " +
					"registered in this eNom account. Changing it registers a new name server and deletes the old one.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"ip": schema.StringAttribute{
				Required:    true,
				Description: "IPv4 address of the name server. eNom registers one address per name server.",
			},
		},
	}
}

func (r *RegisteredNameserverResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg RegisteredNameserverModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !cfg.Name.IsUnknown() && !cfg.Name.IsNull() {
		n := cfg.Name.ValueString()
		if n != strings.ToLower(n) || strings.HasSuffix(n, ".") || strings.Count(n, ".") < 2 {
			resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid name server name",
				fmt.Sprintf("%q: use the full host name in lower case without a trailing dot, e.g. \"ns1.example.net\".", n))
		}
	}
	if !cfg.IP.IsUnknown() && !cfg.IP.IsNull() {
		a, err := netip.ParseAddr(cfg.IP.ValueString())
		if err != nil || !a.Is4() {
			resp.Diagnostics.AddAttributeError(path.Root("ip"), "Invalid IP address",
				fmt.Sprintf("%q is not an IPv4 address.", cfg.IP.ValueString()))
		}
	}
}

func (r *RegisteredNameserverResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data type",
			fmt.Sprintf("Expected *client.Client, got %T", req.ProviderData))
		return
	}
	r.client = c
}

func lockHint(err error) string {
	if client.IsLocked(err) {
		return err.Error() + "\n\neNom refuses name server changes while the domain is locked: unlock it at eNom, " +
			"apply again, then lock it again."
	}
	return err.Error()
}

func (r *RegisteredNameserverResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan RegisteredNameserverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name, ip := plan.Name.ValueString(), plan.IP.ValueString()
	if err := r.client.RegisterNameServer(name, ip); err != nil {
		resp.Diagnostics.AddError("Failed to register name server "+name, lockHint(err))
		return
	}
	plan.ID = types.StringValue(name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *RegisteredNameserverResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state RegisteredNameserverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ns, err := r.client.GetNameServer(state.Name.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Failed to read name server "+state.Name.ValueString(), err.Error())
		return
	}
	state.IP = types.StringValue(pickIP(ns.IPs, state.IP.ValueString()))
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// pickIP returns want if the registry lists it, else the first address (so a changed or extra address shows as a diff).
func pickIP(ips []string, want string) string {
	for _, ip := range ips {
		if ip == want {
			return ip
		}
	}
	if len(ips) > 0 {
		return ips[0]
	}
	return ""
}

func (r *RegisteredNameserverResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state RegisteredNameserverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()
	if oldIP, newIP := state.IP.ValueString(), plan.IP.ValueString(); oldIP != newIP {
		if err := r.client.UpdateNameServer(name, oldIP, newIP); err != nil {
			resp.Diagnostics.AddError("Failed to change the IP address of name server "+name, lockHint(err))
			return
		}
	}
	plan.ID = types.StringValue(name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *RegisteredNameserverResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state RegisteredNameserverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	name := state.Name.ValueString()
	err := r.client.DeleteNameServer(name)
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Failed to delete name server "+name,
			lockHint(err)+"\n\nThe registry also refuses while any domain still uses this name server.")
	}
}

func (r *RegisteredNameserverResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	// terraform import enom_registered_nameserver.ns1 ns1.example.net
	name := strings.ToLower(strings.TrimSuffix(req.ID, "."))
	ns, err := r.client.GetNameServer(name)
	if err != nil {
		resp.Diagnostics.AddError("Failed to read name server "+name+" during import", err.Error())
		return
	}
	state := RegisteredNameserverModel{
		ID:   types.StringValue(name),
		Name: types.StringValue(name),
		IP:   types.StringValue(pickIP(ns.IPs, "")),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
