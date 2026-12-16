package datasources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"terraform-provider-mistershell/internal/client"
)

type aiOptions struct{ client *client.Client }

type aiOptionsModel struct {
	Provider   types.String `tfsdk:"model_provider"`
	ModelID    types.String `tfsdk:"model_id"`
	Underlying types.String `tfsdk:"underlying_model"`
	BaseURL    types.String `tfsdk:"base_url"`
	IDs        types.List   `tfsdk:"ids"`
	Label      types.String `tfsdk:"model_id_label"`
	Discovery  types.Bool   `tfsdk:"discovery_supported"`
	Efforts    types.List   `tfsdk:"reasoning_efforts"`
	Window     types.Int64  `tfsdk:"context_window"`
}

func NewAIModelOptionsDataSource() datasource.DataSource { return &aiOptions{} }

func (d *aiOptions) Metadata(_ context.Context, q datasource.MetadataRequest, p *datasource.MetadataResponse) {
	p.TypeName = q.ProviderTypeName + "_ai_model_options"
}

func (d *aiOptions) Configure(_ context.Context, q datasource.ConfigureRequest, p *datasource.ConfigureResponse) {
	if q.ProviderData == nil {
		return
	}
	c, ok := q.ProviderData.(*client.Client)
	if !ok {
		p.Diagnostics.AddError("Unexpected provider data", "Expected a MisterShell client.")
		return
	}
	d.client = c
}

func (d *aiOptions) Schema(_ context.Context, _ datasource.SchemaRequest, p *datasource.SchemaResponse) {
	p.Schema = schema.Schema{Description: "Reads model suggestions and supported settings from MisterShell 2.2.0 or later. Requires app.ai.read. Core resolves options offline without contacting the AI provider or requiring model credentials.", Attributes: map[string]schema.Attribute{
		"model_provider":      schema.StringAttribute{Required: true, Description: "Provider. One of anthropic, azure_openai, bedrock, cohere, google, mistral, ollama, openai, openrouter or xai.", Validators: []validator.String{stringvalidator.OneOf(client.SupportedAIModelProviders...)}},
		"model_id":            schema.StringAttribute{Optional: true, Description: "Model ID, Azure deployment name or Bedrock inference profile. Omit for provider suggestions."},
		"underlying_model":    schema.StringAttribute{Optional: true, Description: "Underlying model ID when the deployment or profile has a custom name."},
		"base_url":            schema.StringAttribute{Optional: true, Description: "Endpoint for determining model capabilities. Omit credentials."},
		"ids":                 schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "Suggested model IDs. An empty list is valid for custom deployments. These suggestions do not restrict the IDs you can register."},
		"model_id_label":      schema.StringAttribute{Computed: true, Description: "Provider-specific label for the identifier."},
		"discovery_supported": schema.BoolAttribute{Computed: true, Description: "Whether Core supports optional live discovery. This lookup never performs discovery."},
		"reasoning_efforts":   schema.ListAttribute{Computed: true, ElementType: types.StringType, Description: "Supported values for config.reasoning_effort. Omit the setting for the provider default."},
		"context_window":      schema.Int64Attribute{Computed: true, Description: "Known context size in tokens, or null when unavailable."},
	}}
}

func (d *aiOptions) Read(ctx context.Context, q datasource.ReadRequest, p *datasource.ReadResponse) {
	var state aiOptionsModel
	p.Diagnostics.Append(q.Config.Get(ctx, &state)...)
	if p.Diagnostics.HasError() {
		return
	}
	options, err := d.client.ModelOptions(ctx, client.AIModelSelection{Provider: state.Provider.ValueString(), ModelID: state.ModelID.ValueString(), UnderlyingModel: state.Underlying.ValueString(), BaseURL: state.BaseURL.ValueString()})
	if err != nil {
		p.Diagnostics.AddError("Cannot read model options", err.Error())
		return
	}
	ids, diags := types.ListValueFrom(ctx, types.StringType, options.IDs)
	p.Diagnostics.Append(diags...)
	efforts, diags := types.ListValueFrom(ctx, types.StringType, options.ReasoningEfforts)
	p.Diagnostics.Append(diags...)
	if p.Diagnostics.HasError() {
		return
	}
	state.IDs = ids
	state.Efforts = efforts
	state.Label = types.StringValue(options.ModelIDLabel)
	state.Discovery = types.BoolValue(options.DiscoverySupported)
	state.Window = types.Int64PointerValue(options.ContextWindow)
	p.Diagnostics.Append(p.State.Set(ctx, &state)...)
}
