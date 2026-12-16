package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"terraform-provider-mistershell/internal/client"
)

var (
	_ resource.Resource                = &AIModelResource{}
	_ resource.ResourceWithImportState = &AIModelResource{}
)

type AIModelResource struct {
	client *client.Client
}

type AIModelResourceModel struct {
	ID        types.Int64   `tfsdk:"id"`
	Name      types.String  `tfsdk:"name"`
	Provider  types.String  `tfsdk:"model_provider"`
	ModelID   types.String  `tfsdk:"model_id"`
	Config    types.Dynamic `tfsdk:"config"`
	IsDefault types.Bool    `tfsdk:"is_default"`
	CreatedAt types.String  `tfsdk:"created_at"`
	UpdatedAt types.String  `tfsdk:"updated_at"`
}

func NewAIModelResource() resource.Resource {
	return &AIModelResource{}
}

func (r *AIModelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ai_model"
}

func (r *AIModelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a MisterShell AI model registration, pairing a provider and provider-specific model id with an opaque per-provider config blob (api_key, base_url, etc.). The config attribute is sensitive: provider secrets are masked by the API and stored from config (not read back).",
		Attributes: map[string]schema.Attribute{
			"id": schema.Int64Attribute{
				Description: "AI model ID.",
				Computed:    true,
				PlanModifiers: []planmodifier.Int64{
					int64UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				Description: "AI model name (1-255 characters).",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, 255),
				},
			},
			"model_provider": schema.StringAttribute{
				Description: "AI provider backing this model. One of: anthropic, azure_openai, bedrock, cohere, google, mistral, ollama, openai, openrouter, xai. (Named `model_provider` because `provider` is a reserved Terraform argument.)",
				Required:    true,
				Validators: []validator.String{
					stringvalidator.OneOf(client.SupportedAIModelProviders...),
				},
			},
			"model_id": schema.StringAttribute{
				Description: "Provider-specific model identifier (e.g. \"claude-3-opus\", \"gpt-4o\").",
				Required:    true,
			},
			"config": schema.DynamicAttribute{
				Description: "Provider settings including api_key, base_url, tls_verify, context_window, reasoning_effort, underlying_model, api_version and region. Use the top-level model_id for the model or deployment. Terraform stores configured secrets in sensitive state. Protect your state backend.",
				Optional:    true,
				Sensitive:   true,
			},
			"is_default": schema.BoolAttribute{
				Description: "Whether this is the default AI model. Defaults to false. Only one model may be the default: setting this to true clears the default flag on all other models. Manage is_default from a single resource to avoid drift.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"created_at": schema.StringAttribute{
				Description: "Creation timestamp.",
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"updated_at": schema.StringAttribute{
				Description: "Last update timestamp.",
				Computed:    true,
			},
		},
	}
}

func (r *AIModelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", "Expected *client.Client")
		return
	}
	r.client = c
}

func (r *AIModelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan AIModelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config, err := dynamicToRawJSON(plan.Config)
	if err != nil {
		resp.Diagnostics.AddError("Error encoding AI model config", err.Error())
		return
	}

	input := client.AIModelCreateInput{
		Name:      plan.Name.ValueString(),
		Provider:  plan.Provider.ValueString(),
		ModelID:   plan.ModelID.ValueString(),
		Config:    config,
		IsDefault: boolValueToPtr(plan.IsDefault),
	}

	model, err := r.client.CreateAIModel(ctx, input)
	if err != nil {
		resp.Diagnostics.AddError("Error creating AI model", err.Error())
		return
	}

	// Preserve config from plan: provider secrets (e.g. api_key) are masked as
	// '***' by the API, so the response config differs from the planned config.
	savedConfig := plan.Config
	mapAIModelResponseToModel(model, &plan)
	plan.Config = savedConfig
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *AIModelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state AIModelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	model, err := r.client.GetAIModel(ctx, state.ID.ValueInt64())
	if err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading AI model", err.Error())
		return
	}

	refreshed, err := reconcileAIJSON(state.Config, model.Config, []string{"api_key", "secret", "secret_key", "token", "password", "access_key"})
	if err != nil {
		resp.Diagnostics.AddError("Error refreshing AI model JSON", err.Error())
		return
	}
	mapAIModelResponseToModel(model, &state)
	state.Config = refreshed
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *AIModelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan AIModelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state AIModelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config, err := dynamicToRawJSON(plan.Config)
	if err != nil {
		resp.Diagnostics.AddError("Error encoding AI model config", err.Error())
		return
	}

	if len(config) == 0 {
		config = []byte(`{}`)
	}

	input := client.AIModelUpdateInput{
		Name:      stringValueToPtr(plan.Name),
		Provider:  stringValueToPtr(plan.Provider),
		ModelID:   stringValueToPtr(plan.ModelID),
		Config:    config,
		IsDefault: boolValueToPtr(plan.IsDefault),
	}

	model, err := r.client.UpdateAIModel(ctx, state.ID.ValueInt64(), input)
	if err != nil {
		resp.Diagnostics.AddError("Error updating AI model", err.Error())
		return
	}

	// Preserve config from plan (provider secrets are masked '***' by the API).
	savedConfig := plan.Config
	mapAIModelResponseToModel(model, &plan)
	plan.Config = savedConfig
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *AIModelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state AIModelResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The API returns 409 if the model is still referenced by an agent; let that
	// error surface so the user can detach the agent first.
	if err := r.client.DeleteAIModel(ctx, state.ID.ValueInt64()); err != nil {
		resp.Diagnostics.AddError("Error deleting AI model", err.Error())
	}
}

func (r *AIModelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id, err := strconv.ParseInt(req.ID, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("Expected integer ID, got: %s", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), types.Int64Value(id))...)
}

// mapAIModelResponseToModel maps the API response to the Terraform model.
// config is set by the caller per the stored-from-config secret rule.
func mapAIModelResponseToModel(model *client.AIModelResponse, m *AIModelResourceModel) {
	m.ID = types.Int64Value(model.ID)
	m.Name = types.StringValue(model.Name)
	m.Provider = types.StringValue(model.Provider)
	m.ModelID = types.StringValue(model.ModelID)
	m.IsDefault = types.BoolValue(model.IsDefault)
	m.CreatedAt = types.StringValue(model.CreatedAt)
	m.UpdatedAt = types.StringValue(model.UpdatedAt)
}

// Keep the provider independent of changing model catalogs. Ask Core for
// capabilities only when validating new settings or a potential legacy config.
func (r *AIModelResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.client == nil {
		return
	}
	var plan, old AIModelResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	}
	if resp.Diagnostics.HasError() || plan.Provider.IsUnknown() || plan.ModelID.IsUnknown() || plan.Config.IsUnknown() {
		return
	}
	raw, err := dynamicToRawJSON(plan.Config)
	if err != nil {
		// Nested values may still be unknown during planning.
		return
	}
	provider := plan.Provider.ValueString()
	var previous *modelSettings
	if plan.Provider.Equal(old.Provider) {
		prior, err := dynamicToRawJSON(old.Config)
		if err != nil {
			return
		}
		previous = &modelSettings{}
		if len(prior) > 0 && json.Unmarshal(prior, previous) != nil {
			previous = nil
		}
	}
	settings, problem := validateModelConfig(provider, raw, previous)
	selection := client.AIModelSelection{Provider: provider}
	if problem == nil {
		if settings.Effort == "" || (plan.Provider.Equal(old.Provider) && plan.ModelID.Equal(old.ModelID) && plan.Config.Equal(old.Config)) {
			return
		}
		selection.ModelID = plan.ModelID.ValueString()
		selection.BaseURL = settings.BaseURL
		selection.UnderlyingModel = settings.UnderlyingModel
	}
	options, err := r.client.ModelOptions(ctx, selection)
	// Older Core can match /options as /{model_id} and reject POST with 405.
	var apiErr *client.APIError
	if client.IsNotFound(err) || (errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusMethodNotAllowed) {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Cannot check AI model options", "Check Core availability, app.ai.read permission and the model settings.")
		return
	}
	if problem != nil {
		resp.Diagnostics.AddAttributeError(path.Root("config"), "Invalid AI model configuration", problem.Error())
	} else if !slices.Contains(options.ReasoningEfforts, settings.Effort) {
		resp.Diagnostics.AddAttributeError(path.Root("config"), "Unsupported reasoning_effort", "Use an effort returned by mistershell_ai_model_options or omit the setting.")
	}
}

type modelSettings struct {
	ModelID         json.RawMessage `json:"model_id"`
	BaseURL         string          `json:"base_url"`
	UnderlyingModel string          `json:"underlying_model"`
	Effort          string          `json:"reasoning_effort"`
	TLSVerify       json.RawMessage `json:"tls_verify"`
	Region          string          `json:"region"`
}

// Core allows unchanged legacy endpoints and missing regions on existing
// models. Check them when creating, changing providers or editing the field.
func validateModelConfig(provider string, raw []byte, previous *modelSettings) (modelSettings, error) {
	var settings modelSettings
	if len(raw) > 0 && json.Unmarshal(raw, &settings) != nil {
		return settings, fmt.Errorf("config must be an object with string provider settings")
	}
	if settings.ModelID != nil {
		return settings, fmt.Errorf("move config.model_id to the top-level model_id argument. Core discards nested model IDs")
	}
	if v := string(settings.TLSVerify); v != "" && v != "true" && v != "false" {
		return settings, fmt.Errorf("tls_verify must be a boolean")
	}
	base := settings.BaseURL
	changed := previous == nil || previous.BaseURL != base
	if base != "" {
		u, err := url.Parse(base)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || (changed && u.RawQuery != "") || u.Fragment != "" {
			return settings, fmt.Errorf("use an HTTP or HTTPS base_url without credentials, query or fragment")
		}
		if provider == "ollama" && changed && !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/v1") {
			return settings, fmt.Errorf("Ollama base_url must end in /v1")
		}
	} else if changed && (provider == "ollama" || provider == "azure_openai") {
		return settings, fmt.Errorf("provide a base_url reachable from Core")
	}
	if provider == "bedrock" && strings.TrimSpace(settings.Region) == "" && (previous == nil || previous.Region != "") {
		return settings, fmt.Errorf("provide an AWS region for Bedrock")
	}
	return settings, nil
}
