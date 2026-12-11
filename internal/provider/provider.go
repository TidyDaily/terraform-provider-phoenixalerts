package provider

import (
	"context"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/TidyDaily/terraform-provider-phoenixalerts/internal/client"
)

var _ provider.Provider = &phoenixProvider{}

type phoenixProvider struct {
	version string
}

type providerModel struct {
	APIKey  types.String `tfsdk:"api_key"`
	BaseURL types.String `tfsdk:"base_url"`
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &phoenixProvider{version: version}
	}
}

func (p *phoenixProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "phoenixalerts"
	resp.Version = p.version
}

func (p *phoenixProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage a Phoenix Alerts account (teams, members, schedules, escalation policies, services, maintenance windows) through the Management API.",
		Attributes: map[string]schema.Attribute{
			"api_key": schema.StringAttribute{
				MarkdownDescription: "Management API key (prefix `pm_`). Defaults to the `PHOENIXALERTS_API_KEY` environment variable. Prefer the environment variable so the key stays out of configuration files.",
				Optional:            true,
				Sensitive:           true,
			},
			"base_url": schema.StringAttribute{
				MarkdownDescription: "API base URL. Defaults to `" + client.DefaultBaseURL + "`.",
				Optional:            true,
			},
		},
	}
}

func (p *phoenixProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if cfg.APIKey.IsUnknown() || cfg.BaseURL.IsUnknown() {
		resp.Diagnostics.AddError("Provider configuration not known yet", "api_key and base_url must be known at plan time.")
		return
	}

	apiKey := os.Getenv("PHOENIXALERTS_API_KEY")
	if !cfg.APIKey.IsNull() {
		apiKey = cfg.APIKey.ValueString()
	}
	if apiKey == "" {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "Missing API key",
			"Set the PHOENIXALERTS_API_KEY environment variable or the api_key provider attribute to a management key.")
		return
	}
	// Never echo the key, not even a prefix of it.
	if !strings.HasPrefix(apiKey, "pm_") {
		resp.Diagnostics.AddAttributeWarning(path.Root("api_key"), "API key is not a management key",
			"Management keys start with pm_. Ingestion (pi_) and read-only (pr_) keys get 403 on every route this provider uses.")
	}

	baseURL := client.DefaultBaseURL
	if !cfg.BaseURL.IsNull() && cfg.BaseURL.ValueString() != "" {
		baseURL = cfg.BaseURL.ValueString()
	}

	c := client.New(baseURL, apiKey, "terraform-provider-phoenixalerts/"+p.version)
	resp.ResourceData = c
	resp.DataSourceData = c
}

func (p *phoenixProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewTeamResource,
		NewUserResource,
		NewTeamMemberResource,
		NewTeamScheduleResource,
		NewContactMethodResource,
		NewEscalationPolicyResource,
		NewServiceResource,
		NewMaintenanceWindowResource,
	}
}

func (p *phoenixProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewTeamDataSource,
		NewUserDataSource,
		NewServiceDataSource,
	}
}
