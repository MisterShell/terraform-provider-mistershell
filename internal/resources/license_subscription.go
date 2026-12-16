package resources

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"terraform-provider-mistershell/internal/client"
)

type licenseSubscription struct{ client *client.Client }

type subscriptionModel struct {
	ID             types.Int64  `tfsdk:"id"`
	SubscriptionID types.String `tfsdk:"subscription_id"`
	Token          types.String `tfsdk:"token_wo"`
	Revision       types.Int64  `tfsdk:"token_revision"`
	Confirm        types.Bool   `tfsdk:"confirm_replace_installed"`
	Fingerprint    types.String `tfsdk:"fingerprint"`
}

var tokenPattern = regexp.MustCompile(`^msr_[A-Za-z0-9_-]{43}$`)

func NewLicenseSubscriptionResource() resource.Resource { return &licenseSubscription{} }

func (r *licenseSubscription) Metadata(_ context.Context, q resource.MetadataRequest, p *resource.MetadataResponse) {
	p.TypeName = q.ProviderTypeName + "_license_subscription"
}

func (r *licenseSubscription) Schema(_ context.Context, _ resource.SchemaRequest, p *resource.SchemaResponse) {
	p.Schema = schema.Schema{Description: "Registers a license subscription on MisterShell 2.2.0 or later. Requires Terraform 1.11 or later for write-only tokens. Registering the first subscription replaces the installed license set. Removing the last removes subscription-managed licenses.", Attributes: map[string]schema.Attribute{
		"id":                        schema.Int64Attribute{Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}, Description: "Local registration ID used for import."},
		"subscription_id":           schema.StringAttribute{Required: true, Description: "Subscription ID from the issuer. Use a separate resource for a different subscription.", Validators: []validator.String{stringvalidator.RegexMatches(client.SubscriptionIDPattern, "Use sub_ followed by 26 lowercase letters or digits.")}},
		"token_wo":                  schema.StringAttribute{Optional: true, WriteOnly: true, Sensitive: true, Description: "Issuer token. Required on creation and rotation. Terraform never stores it in state. Omit together with token_revision for an imported registration."},
		"token_revision":            schema.Int64Attribute{Optional: true, Description: "Positive revision of token_wo. Increase it to rotate the token in place. Changing the token alone has no effect.", Validators: []validator.Int64{int64validator.AtLeast(1)}},
		"confirm_replace_installed": schema.BoolAttribute{Optional: true, Description: "Explicitly confirm replacement of existing manual licenses on registration. Requires fingerprint and app.licenses.delete."},
		"fingerprint":               schema.StringAttribute{Optional: true, Description: "Reviewed 64-character lowercase SHA-256 fingerprint from mistershell_license_management. Supply the reviewed value as a literal or input variable.", Validators: []validator.String{stringvalidator.RegexMatches(client.FingerprintPattern, "Expected a lowercase SHA-256 fingerprint.")}},
	}}
}

func (r *licenseSubscription) Configure(_ context.Context, q resource.ConfigureRequest, p *resource.ConfigureResponse) {
	if q.ProviderData == nil {
		return
	}
	c, ok := q.ProviderData.(*client.Client)
	if !ok {
		p.Diagnostics.AddError("Unexpected provider data", "Expected a MisterShell client.")
		return
	}
	r.client = c
}

func (r *licenseSubscription) ModifyPlan(ctx context.Context, q resource.ModifyPlanRequest, p *resource.ModifyPlanResponse) {
	if q.Plan.Raw.IsNull() {
		return
	}
	var input, old subscriptionModel
	p.Diagnostics.Append(q.Config.Get(ctx, &input)...)
	create := q.State.Raw.IsNull()
	if !create {
		p.Diagnostics.Append(q.State.Get(ctx, &old)...)
	}
	if p.Diagnostics.HasError() {
		return
	}
	if !create && !input.SubscriptionID.IsUnknown() && !old.SubscriptionID.Equal(input.SubscriptionID) {
		p.Diagnostics.AddAttributeError(path.Root("subscription_id"), "Registration identity cannot change", "Register the new subscription separately before removing the old registration.")
		return
	}
	if input.Token.IsNull() != input.Revision.IsNull() || (create && input.Token.IsNull()) || (!create && input.Revision.IsNull() && !old.Revision.IsNull()) {
		p.Diagnostics.AddError("Missing subscription credentials", "Provide token_wo and token_revision together. Both may be omitted only on an imported registration without a managed token.")
		return
	}
	if !input.Token.IsNull() && !input.Token.IsUnknown() && !tokenPattern.MatchString(input.Token.ValueString()) {
		p.Diagnostics.AddAttributeError(path.Root("token_wo"), "Invalid subscription token", "Supply the msr_ token from the license email.")
		return
	}
	if !create && !input.Revision.IsUnknown() && input.Revision.ValueInt64() < old.Revision.ValueInt64() {
		p.Diagnostics.AddAttributeError(path.Root("token_revision"), "Revision decreased", "Increase token_revision to rotate the token.")
		return
	}
	if !create || r.client == nil {
		return
	}
	m, err := r.client.LicenseManagement(ctx)
	if err != nil {
		p.Diagnostics.AddError("Cannot check license ownership", err.Error())
		return
	}
	if m.SubscriptionCount == 0 && m.InstalledCount > 0 {
		if !input.Confirm.ValueBool() || input.Fingerprint.ValueString() != m.Fingerprint {
			p.Diagnostics.AddError("Review installed licenses", "The first subscription replaces installed licenses. Review mistershell_license_management, set confirm_replace_installed to true and supply the reviewed fingerprint.")
		}
	} else if input.Confirm.ValueBool() || !input.Fingerprint.IsNull() {
		p.Diagnostics.AddError("Unexpected replacement confirmation", "Remove confirm_replace_installed and fingerprint when no manual licenses need replacement.")
	}
}

// Terraform nulls write-only attributes in plans and state. Retrieve the
// credential exclusively from configuration at apply time.
func (r *licenseSubscription) save(ctx context.Context, plan *subscriptionModel, token types.String, rotate bool) error {
	if !tokenPattern.MatchString(token.ValueString()) || plan.Revision.ValueInt64() < 1 {
		return fmt.Errorf("provide a valid token_wo and positive token_revision")
	}
	in := client.SubscriptionInput{SubscriptionID: plan.SubscriptionID.ValueString(), Token: token.ValueString(), UpdateToken: rotate}
	if !rotate {
		in.Confirm = plan.Confirm.ValueBool()
		in.Fingerprint = plan.Fingerprint.ValueString()
	}
	saved, err := r.client.SaveSubscription(ctx, in)
	if err != nil {
		return err
	}
	if rotate && saved.ID != plan.ID.ValueInt64() {
		return fmt.Errorf("the registration changed during token rotation. Refresh state before retrying")
	}
	plan.ID = types.Int64Value(saved.ID)
	plan.Token = types.StringNull()
	return nil
}

func (r *licenseSubscription) Create(ctx context.Context, q resource.CreateRequest, p *resource.CreateResponse) {
	var plan subscriptionModel
	var token types.String
	p.Diagnostics.Append(q.Plan.Get(ctx, &plan)...)
	p.Diagnostics.Append(q.Config.GetAttribute(ctx, path.Root("token_wo"), &token)...)
	if p.Diagnostics.HasError() {
		return
	}
	if err := r.save(ctx, &plan, token, false); err != nil {
		p.Diagnostics.AddError("Cannot register subscription", err.Error())
		return
	}
	p.Diagnostics.Append(p.State.Set(ctx, &plan)...)
}

func (r *licenseSubscription) Read(ctx context.Context, q resource.ReadRequest, p *resource.ReadResponse) {
	p.State = q.State
	var state subscriptionModel
	p.Diagnostics.Append(q.State.Get(ctx, &state)...)
	if p.Diagnostics.HasError() {
		return
	}
	row, err := r.client.LicenseSubscription(ctx, state.ID.ValueInt64(), "")
	if err != nil {
		p.Diagnostics.AddError("Cannot read subscription", err.Error())
		return
	}
	if row == nil {
		p.State.RemoveResource(ctx)
		return
	}
	if !state.SubscriptionID.IsNull() && row.SubscriptionID != state.SubscriptionID.ValueString() {
		p.Diagnostics.AddError("Unexpected subscription identity", "Check the local registration ID before continuing.")
		return
	}
	state.SubscriptionID = types.StringValue(row.SubscriptionID)
	p.Diagnostics.Append(p.State.Set(ctx, &state)...)
}

func (r *licenseSubscription) Update(ctx context.Context, q resource.UpdateRequest, p *resource.UpdateResponse) {
	p.State = q.State
	var plan, state subscriptionModel
	p.Diagnostics.Append(q.Plan.Get(ctx, &plan)...)
	p.Diagnostics.Append(q.State.Get(ctx, &state)...)
	if p.Diagnostics.HasError() {
		return
	}
	if !plan.Revision.Equal(state.Revision) {
		var token types.String
		p.Diagnostics.Append(q.Config.GetAttribute(ctx, path.Root("token_wo"), &token)...)
		if p.Diagnostics.HasError() {
			return
		}
		if err := r.save(ctx, &plan, token, true); err != nil {
			p.Diagnostics.AddError("Cannot rotate subscription token", err.Error())
			return
		}
	}
	p.Diagnostics.Append(p.State.Set(ctx, &plan)...)
}

func (r *licenseSubscription) Delete(ctx context.Context, q resource.DeleteRequest, p *resource.DeleteResponse) {
	p.State = q.State
	var state subscriptionModel
	p.Diagnostics.Append(q.State.Get(ctx, &state)...)
	if p.Diagnostics.HasError() {
		return
	}
	pending, unconfirmed, err := r.client.DeleteSubscription(ctx, state.ID.ValueInt64())
	if err != nil {
		p.Diagnostics.AddError("Cannot remove subscription", err.Error())
		return
	}
	if pending {
		p.Diagnostics.AddWarning("License activation pending", "The registration was removed. Check mistershell_license_status after reconciliation.")
	}
	if unconfirmed {
		p.Diagnostics.AddWarning("Remote release unconfirmed", "The local registration was removed. Check with the issuer before registering on another installation.")
	}
}

func (r *licenseSubscription) ImportState(ctx context.Context, q resource.ImportStateRequest, p *resource.ImportStateResponse) {
	id, err := strconv.ParseInt(q.ID, 10, 32)
	if err != nil || id < 1 {
		p.Diagnostics.AddError("Invalid registration ID", "Import using the positive numeric local registration ID.")
		return
	}
	p.Diagnostics.Append(p.State.SetAttribute(ctx, path.Root("id"), types.Int64Value(id))...)
}
