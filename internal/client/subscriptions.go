package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const subscriptionPath = "/api/v1/license-subscriptions"

var SubscriptionIDPattern = regexp.MustCompile(`^sub_[a-z0-9]{26}$`)
var FingerprintPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type SubscriptionInput struct {
	SubscriptionID string `json:"subscription_id"`
	Token          string `json:"token"`
	UpdateToken    bool   `json:"update_token,omitempty"`
	Confirm        bool   `json:"confirm_replace_installed,omitempty"`
	Fingerprint    string `json:"fingerprint,omitempty"`
}

type Subscription struct {
	ID              int64   `json:"id"`
	SubscriptionID  string  `json:"subscription_id"`
	LastCheckedAt   *string `json:"last_checked_at"`
	LastCheckStatus string  `json:"last_check_status"`
	LastCheckError  *string `json:"last_check_error"`
	LastSyncAt      *string `json:"last_sync_at"`
	LastSyncStatus  *string `json:"last_sync_status"`
	LastSyncError   *string `json:"last_sync_error"`
}

func (s Subscription) valid() bool {
	return s.ID > 0 && SubscriptionIDPattern.MatchString(s.SubscriptionID)
}

type Management struct {
	SubscriptionCount int64  `json:"subscription_count"`
	InstalledCount    int64  `json:"installed_count"`
	ManualCount       int64  `json:"manual_count"`
	Fingerprint       string `json:"fingerprint"`
	UpdaterEnabled    bool   `json:"updater_enabled"`
}

func (c *Client) LicenseManagement(ctx context.Context) (Management, error) {
	// Missing or null counters must never authorize a change of ownership.
	m := Management{SubscriptionCount: -1, InstalledCount: -1, ManualCount: -1}
	raw, err := c.doRequest(ctx, http.MethodGet, subscriptionPath+"/management", nil)
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(raw, &m); err != nil || !FingerprintPattern.MatchString(m.Fingerprint) ||
		m.SubscriptionCount < 0 || m.ManualCount < 0 || m.ManualCount > m.InstalledCount {
		return m, errors.New("invalid license management response")
	}
	return m, nil
}

// The API has a paginated list, no single-registration GET. Only a successful
// complete listing proves removal. Never treat a missing endpoint as deletion.
func (c *Client) LicenseSubscription(ctx context.Context, id int64, external string) (*Subscription, error) {
	total := -1
	rows, err := paginate(ctx, func(page int) ([]Subscription, *PaginationMeta, error) {
		params := url.Values{"page": {strconv.Itoa(page)}, "size": {"100"}}
		raw, meta, err := c.doRequestWithMeta(ctx, http.MethodGet, subscriptionPath+"?"+params.Encode(), nil)
		if err != nil {
			return nil, nil, err
		}
		var items []Subscription
		if err = json.Unmarshal(raw, &items); err != nil || items == nil || meta == nil ||
			meta.Page != page || meta.Total < 0 || meta.Pages < 0 ||
			(total >= 0 && meta.Total != total) || (meta.Pages > page && len(items) == 0) {
			return nil, nil, errors.New("incomplete license subscription list")
		}
		total = meta.Total
		return items, meta, nil
	})
	if err != nil {
		return nil, err
	}
	if len(rows) != total {
		return nil, errors.New("incomplete license subscription list")
	}
	var match *Subscription
	for i, s := range rows {
		if !s.valid() {
			return nil, errors.New("invalid license subscription identity")
		}
		if s.ID == id || s.SubscriptionID == external {
			if match != nil {
				return nil, errors.New("multiple matching license subscriptions")
			}
			match = &rows[i]
		}
	}
	return match, nil
}

func (c *Client) SaveSubscription(ctx context.Context, in SubscriptionInput) (*Subscription, error) {
	raw, err := c.doRequest(ctx, http.MethodPost, subscriptionPath, in)
	if err != nil {
		// A validation or upstream error may reflect the supplied token.
		var api *APIError
		if errors.As(err, &api) {
			return nil, fmt.Errorf("subscription request failed (HTTP %d). Check the token, permissions and current license management state", api.StatusCode)
		}
		if IsNotFound(err) {
			return nil, errors.New("subscription or registration not found (HTTP 404)")
		}
		return nil, errors.New("subscription request failed. Check connectivity and registration status before retrying")
	}
	var s Subscription
	if json.Unmarshal(raw, &s) != nil || !s.valid() || s.SubscriptionID != in.SubscriptionID {
		return nil, errors.New("unexpected subscription identity in response")
	}
	return &s, nil
}

func (c *Client) DeleteSubscription(ctx context.Context, id int64) (pending, unconfirmed bool, err error) {
	envelope, status, err := c.send(ctx, http.MethodDelete, subscriptionPath+"/"+strconv.FormatInt(id, 10), "application/json", nil)
	if err != nil {
		return false, false, err
	}
	return status == http.StatusAccepted, strings.Contains(envelope.Message, "Release on the license server could not be confirmed"), nil
}
