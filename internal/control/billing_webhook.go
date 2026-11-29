package control

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"veltrix/internal/shared"
)

// billingWebhookEvent is the stable contract between Yevqo and the separately
// operated payment service. The payment service never receives database access.
type billingWebhookEvent struct {
	EventID string `json:"event_id"`
	Type string `json:"type"`
	OccurredAt string `json:"occurred_at"`
	UserID int64 `json:"user_id"`
	Plan string `json:"plan"`
	Provider string `json:"provider"`
	CustomerID string `json:"customer_id"`
	SubscriptionID string `json:"subscription_id"`
	Status string `json:"status"`
	PeriodStart string `json:"current_period_start"`
	PeriodEnd string `json:"current_period_end"`
	CancelAtPeriodEnd bool `json:"cancel_at_period_end"`
}

func billingSignatureValid(secret, timestamp string, body []byte, signature string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp + "."))
	_, _ = mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	got := strings.TrimPrefix(strings.TrimSpace(signature), "sha256=")
	decoded, err := hex.DecodeString(got)
	if err != nil { return false }
	expectedBytes, _ := hex.DecodeString(expected)
	return hmac.Equal(decoded, expectedBytes)
}

func parseBillingTime(value string) (interface{}, error) {
	if strings.TrimSpace(value) == "" { return nil, nil }
	t, err := time.Parse(time.RFC3339, value)
	if err != nil { return nil, fmt.Errorf("timestamp must be RFC3339") }
	return t.UTC(), nil
}

// handleBillingWebhook accepts signed lifecycle events from the external
// billing service. Event IDs are persisted transactionally for idempotency.
func (s *Server) handleBillingWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { http.Error(w, "method not allowed", http.StatusMethodNotAllowed); return }
	secret := strings.TrimSpace(os.Getenv("YEVQO_BILLING_WEBHOOK_SECRET"))
	if len(secret) < 32 { apiError(w, shared.ErrInternal("external billing webhook is not configured")); return }
	timestamp := strings.TrimSpace(r.Header.Get("X-Yevqo-Timestamp"))
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || time.Since(time.Unix(unix, 0)) > 5*time.Minute || time.Until(time.Unix(unix, 0)) > 5*time.Minute {
		apiError(w, shared.ErrUnauthorized("billing webhook timestamp is invalid or expired")); return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64*1024))
	if err != nil { apiError(w, shared.ErrBadRequest("billing webhook body is invalid or too large")); return }
	if !billingSignatureValid(secret, timestamp, body, r.Header.Get("X-Yevqo-Signature")) {
		apiError(w, shared.ErrUnauthorized("billing webhook signature is invalid")); return
	}
	var event billingWebhookEvent
	decErr := json.Unmarshal(body, &event)
	if decErr != nil { apiError(w, shared.ErrBadRequest("invalid billing event JSON")); return }
	event.EventID = strings.TrimSpace(event.EventID)
	event.Type = strings.TrimSpace(event.Type)
	event.Plan = strings.ToLower(strings.TrimSpace(event.Plan))
	event.Provider = strings.TrimSpace(event.Provider)
	event.SubscriptionID = strings.TrimSpace(event.SubscriptionID)
	if event.EventID == "" || len(event.EventID)>191 || event.UserID<1 || event.SubscriptionID=="" || len(event.SubscriptionID)>191 || len(event.CustomerID)>191 {
		apiError(w, shared.ErrBadRequest("event_id, positive user_id and subscription_id are required")); return
	}
	if event.Plan!="free" && event.Plan!="pro" && event.Plan!="advanced" { apiError(w, shared.ErrBadRequest("unknown subscription plan")); return }
	if event.Provider=="" { event.Provider="external" }
	if len(event.Provider)>48 || strings.ContainsAny(event.Provider, "\r\n\x00") { apiError(w, shared.ErrBadRequest("invalid billing provider")); return }
	occurred:=time.Now().UTC()
	if event.OccurredAt!="" { occurred,err=time.Parse(time.RFC3339,event.OccurredAt); if err!=nil { apiError(w,shared.ErrBadRequest("occurred_at must be RFC3339")); return }; occurred=occurred.UTC() }
	periodStart,err:=parseBillingTime(event.PeriodStart); if err!=nil { apiError(w,shared.ErrBadRequest(err.Error())); return }
	periodEnd,err:=parseBillingTime(event.PeriodEnd); if err!=nil { apiError(w,shared.ErrBadRequest(err.Error())); return }
	if periodStart!=nil && periodEnd!=nil && periodEnd.(time.Time).Before(periodStart.(time.Time)) { apiError(w,shared.ErrBadRequest("billing period end precedes start")); return }

	active := event.Type=="subscription.activated" || event.Type=="subscription.renewed" || event.Type=="subscription.updated"
	ended := event.Type=="subscription.canceled" || event.Type=="subscription.expired" || event.Type=="subscription.payment_failed"
	if !active && !ended { apiError(w,shared.ErrBadRequest("unsupported billing event type")); return }
	if active && event.Status!="" && event.Status!="active" && event.Status!="trialing" { apiError(w,shared.ErrBadRequest("active event status must be active or trialing")); return }
	if ended && event.Type!="subscription.payment_failed" && event.Status!="" && event.Status!="canceled" && event.Status!="expired" { apiError(w,shared.ErrBadRequest("ended event status must be canceled or expired")); return }

	digest:=sha256.Sum256(body)
	tx,err:=s.db.conn.BeginTx(r.Context(),nil); if err!=nil { apiError(w,shared.ErrInternal("could not begin billing event")); return }; defer tx.Rollback()
	result,err:=tx.ExecContext(r.Context(),`INSERT IGNORE INTO billing_webhook_events(event_id,event_type,occurred_at,payload_sha256) VALUES(?,?,?,?)`,event.EventID,event.Type,occurred,hex.EncodeToString(digest[:]))
	if err!=nil { apiError(w,shared.ErrInternal("could not record billing event")); return }
	affected,rowsErr:=result.RowsAffected()
	if rowsErr!=nil { apiError(w,shared.ErrInternal("could not inspect billing event insert")); return }
	if affected==0 {
		var previousDigest string
		if err=tx.QueryRowContext(r.Context(),`SELECT payload_sha256 FROM billing_webhook_events WHERE event_id=?`,event.EventID).Scan(&previousDigest); err!=nil { apiError(w,shared.ErrInternal("could not verify duplicate billing event")); return }
		if previousDigest!=hex.EncodeToString(digest[:]) { apiError(w,shared.ErrConflict("billing event ID was reused with a different payload")); return }
		if err:=tx.Commit(); err!=nil { apiError(w,shared.ErrInternal("could not commit duplicate billing event")); return }; writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"duplicate":true}); return
	}
	var existingOwner int64
	ownerErr:=tx.QueryRowContext(r.Context(),`SELECT user_id FROM user_subscriptions WHERE provider=? AND external_subscription_id=? FOR UPDATE`,event.Provider,event.SubscriptionID).Scan(&existingOwner)
	if ownerErr==nil && existingOwner!=event.UserID { apiError(w,shared.ErrConflict("external subscription is already linked to another account")); return }
	if ownerErr!=nil && ownerErr!=sql.ErrNoRows { apiError(w,shared.ErrInternal("could not verify external subscription owner")); return }
	var exists int
	if err=tx.QueryRowContext(r.Context(),`SELECT COUNT(*) FROM users WHERE id=?`,event.UserID).Scan(&exists); err!=nil || exists!=1 { apiError(w,shared.ErrNotFound("billing account not found")); return }
	var lastEvent sql.NullTime
	lastEventErr:=tx.QueryRowContext(r.Context(),`SELECT last_event_at FROM user_subscriptions WHERE provider=? AND external_subscription_id=? FOR UPDATE`,event.Provider,event.SubscriptionID).Scan(&lastEvent)
	if lastEventErr!=nil && lastEventErr!=sql.ErrNoRows { apiError(w,shared.ErrInternal("could not check subscription event ordering")); return }
	if lastEvent.Valid && !occurred.After(lastEvent.Time) { if err:=tx.Commit(); err!=nil { apiError(w,shared.ErrInternal("could not commit stale billing event")); return }; writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"stale":true}); return }
	status:="active"
	if event.Type=="subscription.canceled" { status="canceled" } else if event.Type=="subscription.expired" { status="expired" } else if event.Type=="subscription.payment_failed" { status="past_due" } else if event.Status=="trialing" { status="trialing" }
	_,err=tx.ExecContext(r.Context(),`INSERT INTO user_subscriptions(user_id,plan_code,status,provider,external_customer_id,external_subscription_id,current_period_start,current_period_end,cancel_at_period_end,last_event_at) VALUES(?,?,?,?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE user_id=VALUES(user_id),plan_code=VALUES(plan_code),status=VALUES(status),external_customer_id=VALUES(external_customer_id),current_period_start=VALUES(current_period_start),current_period_end=VALUES(current_period_end),cancel_at_period_end=VALUES(cancel_at_period_end),last_event_at=VALUES(last_event_at)`,event.UserID,event.Plan,status,event.Provider,nullIfEmpty(event.CustomerID),event.SubscriptionID,periodStart,periodEnd,event.CancelAtPeriodEnd,occurred)
	if err!=nil { apiError(w,shared.ErrInternal("could not update subscription record")); return }
	// The paid plan is effective only while active/trialing and within its period.
	// Payment failures retain access until the paid-through date; expiry/cancel
	// events downgrade to Free only when cancellation is effective now.
	if active {
		_,err=tx.ExecContext(r.Context(),`UPDATE users SET status=? WHERE id=? AND status<>'blocked'`,event.Plan,event.UserID)
	} else if event.Type=="subscription.expired" || (event.Type=="subscription.canceled" && !event.CancelAtPeriodEnd) {
		_,err=tx.ExecContext(r.Context(),`UPDATE users SET status='free' WHERE id=? AND status<>'blocked'`,event.UserID)
	}
	if err!=nil { apiError(w,shared.ErrInternal("could not apply subscription entitlement")); return }
	if err=tx.Commit(); err!=nil { apiError(w,shared.ErrInternal("could not commit billing event")); return }
	writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"duplicate":false})
}

func nullIfEmpty(value string) interface{} { if strings.TrimSpace(value)=="" { return nil }; return value }
