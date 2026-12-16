package datasources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"terraform-provider-mistershell/internal/client"
)

type licenseReader struct{ client *client.Client }

func (d *licenseReader) Configure(_ context.Context, q datasource.ConfigureRequest, p *datasource.ConfigureResponse) {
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

type licenseSubscription struct{ licenseReader }

type licenseManagement struct{ licenseReader }

func NewLicenseSubscriptionDataSource() datasource.DataSource { return &licenseSubscription{} }

func NewLicenseManagementDataSource() datasource.DataSource { return &licenseManagement{} }

func (d *licenseSubscription) Metadata(_ context.Context, q datasource.MetadataRequest, p *datasource.MetadataResponse) {
	p.TypeName = q.ProviderTypeName + "_license_subscription"
}

func (d *licenseManagement) Metadata(_ context.Context, q datasource.MetadataRequest, p *datasource.MetadataResponse) {
	p.TypeName = q.ProviderTypeName + "_license_management"
}

type subscriptionModel struct {
	ID             types.Int64  `tfsdk:"id"`
	SubscriptionID types.String `tfsdk:"subscription_id"`
	Checked        types.String `tfsdk:"last_checked_at"`
	CheckStatus    types.String `tfsdk:"last_check_status"`
	CheckError     types.String `tfsdk:"last_check_error"`
	Synced         types.String `tfsdk:"last_sync_at"`
	SyncStatus     types.String `tfsdk:"last_sync_status"`
	SyncError      types.String `tfsdk:"last_sync_error"`
}

func (d *licenseSubscription) Schema(_ context.Context, _ datasource.SchemaRequest, p *datasource.SchemaResponse) {
	p.Schema = schema.Schema{Description: "Reads a subscription registration without contacting the issuer. Set exactly one of id or subscription_id. Requires MisterShell 2.2.0 and app.licenses.read.", Attributes: map[string]schema.Attribute{
		"id":                schema.Int64Attribute{Optional: true, Computed: true, Description: "Numeric local registration ID."},
		"subscription_id":   schema.StringAttribute{Optional: true, Computed: true, Description: "Exact external subscription ID from the issuer."},
		"last_checked_at":   schema.StringAttribute{Computed: true, Description: "Time of the latest verification, or null."},
		"last_check_status": schema.StringAttribute{Computed: true, Description: "Verification result. One of ok, empty, unauthorized or error."},
		"last_check_error":  schema.StringAttribute{Computed: true, Description: "Latest verification error, or null."},
		"last_sync_at":      schema.StringAttribute{Computed: true, Description: "Time of the latest license synchronization, or null."},
		"last_sync_status":  schema.StringAttribute{Computed: true, Description: "Synchronization result. One of ok, pending, partial, error or null."},
		"last_sync_error":   schema.StringAttribute{Computed: true, Description: "Latest synchronization error, or null."},
	}}
}

func (d *licenseSubscription) Read(ctx context.Context, q datasource.ReadRequest, p *datasource.ReadResponse) {
	var state subscriptionModel
	p.Diagnostics.Append(q.Config.Get(ctx, &state)...)
	if p.Diagnostics.HasError() {
		return
	}
	if state.ID.IsNull() == state.SubscriptionID.IsNull() || (!state.ID.IsNull() && state.ID.ValueInt64() < 1) || (!state.SubscriptionID.IsNull() && !client.SubscriptionIDPattern.MatchString(state.SubscriptionID.ValueString())) {
		p.Diagnostics.AddError("Invalid subscription lookup", "Set exactly one positive local id or valid subscription_id.")
		return
	}
	row, err := d.client.LicenseSubscription(ctx, state.ID.ValueInt64(), state.SubscriptionID.ValueString())
	if err != nil {
		p.Diagnostics.AddError("Cannot read subscription", err.Error())
		return
	}
	if row == nil {
		p.Diagnostics.AddError("Subscription not found", "No matching registration exists on this installation.")
		return
	}
	state.ID = types.Int64Value(row.ID)
	state.SubscriptionID = types.StringValue(row.SubscriptionID)
	state.Checked = stringPtrToValue(row.LastCheckedAt)
	state.CheckStatus = types.StringValue(row.LastCheckStatus)
	state.CheckError = stringPtrToValue(row.LastCheckError)
	state.Synced = stringPtrToValue(row.LastSyncAt)
	state.SyncStatus = stringPtrToValue(row.LastSyncStatus)
	state.SyncError = stringPtrToValue(row.LastSyncError)
	p.Diagnostics.Append(p.State.Set(ctx, &state)...)
}

func (d *licenseManagement) Schema(_ context.Context, _ datasource.SchemaRequest, p *datasource.SchemaResponse) {
	p.Schema = schema.Schema{Description: "Reads the current license management state. Requires MisterShell 2.2.0 and app.licenses.read. Review installed licenses before approving their replacement.", Attributes: map[string]schema.Attribute{
		"id":                 schema.StringAttribute{Computed: true, Description: "Singleton identity."},
		"subscription_count": schema.Int64Attribute{Computed: true, Description: "Number of registrations. Manual license changes are blocked while this is positive."},
		"installed_count":    schema.Int64Attribute{Computed: true, Description: "Number of installed licenses."},
		"manual_count":       schema.Int64Attribute{Computed: true, Description: "Number of manually installed licenses."},
		"fingerprint":        schema.StringAttribute{Computed: true, Description: "Fingerprint of the current license set. Copy a reviewed value into a separate input. Automatically wiring a live value into confirmation would approve intervening changes."},
		"updater_enabled":    schema.BoolAttribute{Computed: true, Description: "Whether the license_updater scheduled task is enabled."},
	}}
}

func (d *licenseManagement) Read(ctx context.Context, _ datasource.ReadRequest, p *datasource.ReadResponse) {
	m, err := d.client.LicenseManagement(ctx)
	if err != nil {
		p.Diagnostics.AddError("Cannot read license management state", err.Error())
		return
	}
	state := struct {
		ID                string `tfsdk:"id"`
		SubscriptionCount int64  `tfsdk:"subscription_count"`
		InstalledCount    int64  `tfsdk:"installed_count"`
		ManualCount       int64  `tfsdk:"manual_count"`
		Fingerprint       string `tfsdk:"fingerprint"`
		UpdaterEnabled    bool   `tfsdk:"updater_enabled"`
	}{"license_management", m.SubscriptionCount, m.InstalledCount, m.ManualCount, m.Fingerprint, m.UpdaterEnabled}
	p.Diagnostics.Append(p.State.Set(ctx, &state)...)
}
