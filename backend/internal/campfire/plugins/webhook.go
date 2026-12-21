package plugins

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"unicode/utf8"

	"campfire/internal/shared/utils"
)

// Webhook authentication and input limits.
const (
	// WebhookSecretKey is reserved for host-side signing, never a guest setting.
	WebhookSecretKey = "_webhook_secret"
	MaxWebhookBytes  = 64 << 10
	WebhookSkew      = 5 * 60 // Unix seconds, inclusive
)

var webhookMAC = regexp.MustCompile(`^[a-f0-9]{64}$`)

// HasWebhooks reports whether enabling this package requires a signing key.
func (m Manifest) HasWebhooks() bool {
	for _, a := range m.Actions {
		if slices.Contains(a.Triggers, ActionWebhook) {
			return true
		}
	}

	return false
}

// Webhook is the complete guest input, persisted only in the private run
// payload. Encoding []byte rather than RawMessage preserves even whitespace.
type Webhook struct {
	DeliveryID string `json:"delivery_id"`
	Body       []byte `json:"body"`
}

func (w *Webhook) valid() bool {
	return utils.IsValidResourceID(w.DeliveryID) && len(w.Body) > 0 && len(w.Body) <= MaxWebhookBytes && utf8.Valid(w.Body) && json.Valid(w.Body)
}

// WebhookRequest keeps sender authentication separate from the queued input.
type WebhookRequest struct {
	PluginID, ActionID, ServerID string
	Timestamp                    int64
	Signature                    string
	Webhook
}

// Fresh is checked before authentication and again under the queue write lock.
func (r *WebhookRequest) Fresh(now int64) bool {
	return r.Timestamp >= now-WebhookSkew && r.Timestamp <= now+WebhookSkew
}

// ValidHeaders bounds untrusted identifiers before any credential lookup.
func (r *WebhookRequest) ValidHeaders(now int64) bool {
	return r.Fresh(now) && len(r.PluginID) <= 128 && pluginID.MatchString(r.PluginID) && actionID.MatchString(r.ActionID) &&
		utils.IsValidResourceID(r.ServerID) && utils.IsValidResourceID(r.DeliveryID) && webhookMAC.MatchString(r.Signature)
}

// Authentic binds the signature to the exact route and original request bytes.
func (r *WebhookRequest) Authentic(secret string) bool {
	path := "/api/v1/public/plugins/" + r.PluginID + "/webhooks/" + r.ActionID + "/" + r.ServerID
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(strconv.FormatInt(r.Timestamp, 10) + "\n" + r.DeliveryID + "\n" + path + "\n"))
	_, _ = mac.Write(r.Body)

	var expected [2 * sha256.Size]byte
	hex.Encode(expected[:], mac.Sum(nil))

	return hmac.Equal(expected[:], []byte(r.Signature))
}
