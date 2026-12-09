package provider

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/eduardoleal/terraform-provider-phoenixalerts/internal/client"
)

// ---- phoenixalerts_team ----

func NewTeamDataSource() datasource.DataSource { return &teamDataSource{} }

type teamDataSource struct{ client *client.Client }

func (d *teamDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (d *teamDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Look up a team by `id` or `key`.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Team UUID."},
			"key":  schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Team key (slug)."},
			"name": schema.StringAttribute{Computed: true, MarkdownDescription: "Team name."},
		},
	}
}

func (d *teamDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("key"))}
}

func (d *teamDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *teamDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m teamModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var found *client.Team
	if !m.ID.IsNull() {
		var t client.Team
		if _, err := d.client.Do(ctx, http.MethodGet, "/teams/"+m.ID.ValueString(), nil, &t); err != nil {
			addAPIError(&resp.Diagnostics, "read team", err)
			return
		}
		found = &t
	} else {
		teams, err := client.ListAll[client.Team](ctx, d.client, "/teams", nil)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list teams", err)
			return
		}
		for i := range teams {
			if teams[i].Key == m.Key.ValueString() {
				found = &teams[i]
			}
		}
	}
	if found == nil {
		resp.Diagnostics.AddError("Team not found", "No team with key "+m.Key.ValueString()+".")
		return
	}
	m.fill(*found)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// ---- phoenixalerts_user ----

func NewUserDataSource() datasource.DataSource { return &userDataSource{} }

type userDataSource struct{ client *client.Client }

type userModel struct {
	ID            types.String `tfsdk:"id"`
	JiraAccountID types.String `tfsdk:"jira_account_id"`
	Email         types.String `tfsdk:"email"`
	DisplayName   types.String `tfsdk:"display_name"`
	Timezone      types.String `tfsdk:"timezone"`
	Role          types.String `tfsdk:"role"`
	Status        types.String `tfsdk:"status"`
}

func (d *userDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (d *userDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Look up an active user by `jira_account_id` or `email`.",
		Attributes: map[string]schema.Attribute{
			"id":              schema.StringAttribute{Computed: true, MarkdownDescription: "User UUID."},
			"jira_account_id": schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Jira account ID."},
			"email":           schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Email address (case-insensitive match)."},
			"display_name":    schema.StringAttribute{Computed: true, MarkdownDescription: "Display name."},
			"timezone":        schema.StringAttribute{Computed: true, MarkdownDescription: "IANA timezone, or null."},
			"role":            schema.StringAttribute{Computed: true, MarkdownDescription: "`OWNER` or `MEMBER`."},
			"status":          schema.StringAttribute{Computed: true, MarkdownDescription: "User status, e.g. `ACTIVE`."},
		},
	}
}

func (d *userDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(path.MatchRoot("jira_account_id"), path.MatchRoot("email"))}
}

func (d *userDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *userDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m userModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	q := url.Values{}
	if !m.JiraAccountID.IsNull() {
		q.Set("jira_account_id", m.JiraAccountID.ValueString())
	}
	users, err := client.ListAll[client.User](ctx, d.client, "/users", q)
	if err != nil {
		addAPIError(&resp.Diagnostics, "list users", err)
		return
	}
	var found *client.User
	for i, u := range users {
		if (!m.JiraAccountID.IsNull() && u.JiraAccountID == m.JiraAccountID.ValueString()) ||
			(!m.Email.IsNull() && strings.EqualFold(u.Email, m.Email.ValueString())) {
			found = &users[i]
			break
		}
	}
	if found == nil {
		resp.Diagnostics.AddError("User not found", "No active user matches the given jira_account_id or email.")
		return
	}
	m.ID = types.StringValue(found.ID)
	m.JiraAccountID = types.StringValue(found.JiraAccountID)
	m.Email = types.StringValue(found.Email)
	m.DisplayName = types.StringValue(found.DisplayName)
	m.Timezone = stringPtrValue(found.Timezone)
	m.Role = types.StringValue(found.Role)
	m.Status = types.StringValue(found.Status)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// ---- phoenixalerts_service ----

func NewServiceDataSource() datasource.DataSource { return &serviceDataSource{} }

type serviceDataSource struct{ client *client.Client }

func (d *serviceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_service"
}

func (d *serviceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Look up a service by `id` or `key`.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Service UUID."},
			"key":         schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Service key (slug)."},
			"name":        schema.StringAttribute{Computed: true, MarkdownDescription: "Service name."},
			"team_id":     schema.StringAttribute{Computed: true, MarkdownDescription: "Owning team UUID."},
			"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Description."},
		},
	}
}

func (d *serviceDataSource) ConfigValidators(_ context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("key"))}
}

func (d *serviceDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *serviceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m serviceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var found *client.Service
	if !m.ID.IsNull() {
		var s client.Service
		if _, err := d.client.Do(ctx, http.MethodGet, "/services/"+m.ID.ValueString(), nil, &s); err != nil {
			addAPIError(&resp.Diagnostics, "read service", err)
			return
		}
		found = &s
	} else {
		services, err := client.ListAll[client.Service](ctx, d.client, "/services", nil)
		if err != nil {
			addAPIError(&resp.Diagnostics, "list services", err)
			return
		}
		for i := range services {
			if services[i].Key == m.Key.ValueString() {
				found = &services[i]
			}
		}
	}
	if found == nil {
		resp.Diagnostics.AddError("Service not found", "No service with key "+m.Key.ValueString()+".")
		return
	}
	m.fill(*found)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
