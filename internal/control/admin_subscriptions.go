package control

import (
	"context"
	"database/sql"
	"net/http"
	"sort"
	"strings"

	"veltrix/internal/shared"
)

type subscriptionPlan struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	PriceCents   int64  `json:"price_cents"`
	Currency     string `json:"currency"`
	BillingPeriod string `json:"billing_period"`
	MaxAgents    int    `json:"max_agents"`
	APIEnabled   bool   `json:"api_enabled"`
	SortOrder    int    `json:"sort_order"`
}

func (s *Server) loadSubscriptionPlans(ctx context.Context) ([]subscriptionPlan, error) {
	rows, err := s.db.conn.QueryContext(ctx, `SELECT code,display_name,price_cents,currency,billing_period,max_agents,api_enabled,sort_order FROM subscription_plans ORDER BY sort_order,code`)
	if err != nil { return nil, err }
	defer rows.Close()
	plans := make([]subscriptionPlan, 0, 3)
	for rows.Next() {
		var p subscriptionPlan
		if err := rows.Scan(&p.Code,&p.Name,&p.PriceCents,&p.Currency,&p.BillingPeriod,&p.MaxAgents,&p.APIEnabled,&p.SortOrder); err != nil { return nil, err }
		plans = append(plans,p)
	}
	if err := rows.Err(); err != nil { return nil, err }
	return plans,nil
}

func (s *Server) handlePublicSubscriptions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { http.Error(w,"method not allowed",http.StatusMethodNotAllowed); return }
	plans,err:=s.loadSubscriptionPlans(r.Context())
	if err!=nil { apiError(w,shared.ErrInternal("could not load subscription plans")); return }
	writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"plans":plans,"billing":map[string]interface{}{"enabled":externalBillingConfigured(),"mode":"external"}})
}

func (s *Server) handleAdminSubscriptions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		plans,err:=s.loadSubscriptionPlans(r.Context())
		if err!=nil { apiError(w,shared.ErrInternal("could not load subscription plans")); return }
		writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"plans":plans,"billing":map[string]interface{}{"enabled":externalBillingConfigured(),"mode":"external"}})
	case http.MethodPut:
		var in struct { Plans []subscriptionPlan `json:"plans"` }
		if err:=decodeJSON(r,&in);err!=nil { apiError(w,shared.ErrBadRequest("invalid subscription settings JSON: "+err.Error())); return }
		if len(in.Plans)!=3 { apiError(w,shared.ErrBadRequest("exactly Free, Pro and Advanced plans must be submitted")); return }
		seen:=map[string]bool{}
		for i:=range in.Plans {
			p:=&in.Plans[i]
			p.Code=strings.ToLower(strings.TrimSpace(p.Code))
			if p.Code!="free" && p.Code!="pro" && p.Code!="advanced" { apiError(w,shared.ErrBadRequest("unknown subscription plan: "+p.Code)); return }
			if seen[p.Code] { apiError(w,shared.ErrBadRequest("duplicate subscription plan: "+p.Code)); return }
			seen[p.Code]=true
			if p.PriceCents<0 || p.PriceCents>99999999 { apiError(w,shared.ErrBadRequest(p.Code+": price must be between 0 and 999999.99 EUR")); return }
			if p.Code=="free" && p.PriceCents!=0 { apiError(w,shared.ErrBadRequest("Free plan price must remain 0 EUR")); return }
			if p.MaxAgents < -1 || p.MaxAgents==0 || p.MaxAgents>10000 { apiError(w,shared.ErrBadRequest(p.Code+": Agent limit must be -1 (unlimited) or between 1 and 10000")); return }
		}
		if !seen["free"] || !seen["pro"] || !seen["advanced"] { apiError(w,shared.ErrBadRequest("Free, Pro and Advanced plans are all required")); return }
		sort.Slice(in.Plans,func(i,j int)bool{return in.Plans[i].Code<in.Plans[j].Code})
		tx,err:=s.db.conn.BeginTx(r.Context(),nil)
		if err!=nil { apiError(w,shared.ErrInternal("could not begin subscription settings update")); return }
		defer tx.Rollback()
		for _,p:=range in.Plans {
			_,err=tx.ExecContext(r.Context(),`UPDATE subscription_plans SET price_cents=?,max_agents=?,api_enabled=? WHERE code=?`,p.PriceCents,p.MaxAgents,p.APIEnabled,p.Code)
			if err!=nil { apiError(w,shared.ErrInternal("could not save "+p.Code+" subscription plan")); return }
			if !p.APIEnabled {
				if _,err=tx.ExecContext(r.Context(), `UPDATE api_keys SET revoked_at=UTC_TIMESTAMP() WHERE revoked_at IS NULL AND user_id IN (SELECT id FROM users WHERE status=?)`,p.Code); err!=nil {
					apiError(w,shared.ErrInternal("could not revoke API keys for "+p.Code+" plan")); return
				}
			}
		}
		if err=tx.Commit();err!=nil { apiError(w,shared.ErrInternal("could not commit subscription settings")); return }
		admin:=UserFromContext(r.Context())
		if admin!=nil {
			_ = s.db.Log(r.Context(),&shared.LogEntry{UserID:shared.PtrInt64(admin.ID),Action:"subscription_plans_updated",Details:map[string]interface{}{"plans":in.Plans},IP:clientIP(r)})
		}
		plans,err:=s.loadSubscriptionPlans(r.Context())
		if err!=nil { apiError(w,shared.ErrInternal("plans were saved but could not be reloaded")); return }
		writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"plans":plans,"billing":map[string]interface{}{"enabled":externalBillingConfigured(),"mode":"external"}})
	default:
		http.Error(w,"method not allowed",http.StatusMethodNotAllowed)
	}
}

func (s *Server) effectiveDeviceLimit(ctx context.Context, user *shared.User) (int,error) {
	if user==nil { return 1,shared.ErrUnauthorized("not logged in") }
	if user.Username==s.adminUsername { return int(^uint(0)>>1),nil }
	var configured int
	err:=s.db.conn.QueryRowContext(ctx,`SELECT max_agents FROM subscription_plans WHERE code=?`,user.Status).Scan(&configured)
	if err==sql.ErrNoRows { return shared.DeviceLimitFor(user.Status,user.MaxDevices,user.BonusDevices),nil }
	if err!=nil { return 1,err }
	return shared.DeviceLimitForPlan(user.Status,configured,user.MaxDevices,user.BonusDevices),nil
}


// selfServiceFreePlan is deliberately limited to Pro during the development
// period. A zero price in the authoritative catalog is required.
func selfServiceFreePlan(code string, priceCents int64) bool {
	return code == "pro" && priceCents == 0
}

func (s *Server) handleActivateFreeSubscription(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	user := UserFromContext(r.Context())
	if user == nil {
		apiError(w, shared.ErrUnauthorized("not logged in"))
		return
	}
	var in struct {
		Plan string `json:"plan"`
	}
	if err := decodeJSON(r, &in); err != nil {
		apiError(w, shared.ErrBadRequest("invalid free subscription request"))
		return
	}
	in.Plan = strings.ToLower(strings.TrimSpace(in.Plan))
	if in.Plan != "pro" {
		apiError(w, shared.ErrBadRequest("only the Pro plan can be activated for free"))
		return
	}

	tx, err := s.db.conn.BeginTx(r.Context(), nil)
	if err != nil {
		apiError(w, shared.ErrInternal("could not begin free plan activation"))
		return
	}
	defer tx.Rollback()

	var price int64
	if err := tx.QueryRowContext(r.Context(), `SELECT price_cents FROM subscription_plans WHERE code=? FOR UPDATE`, in.Plan).Scan(&price); err != nil {
		apiError(w, shared.ErrInternal("could not load Pro plan price"))
		return
	}
	if !selfServiceFreePlan(in.Plan, price) {
		apiError(w, shared.ErrConflict("Pro is no longer available for free"))
		return
	}

	var status string
	if err := tx.QueryRowContext(r.Context(), `SELECT status FROM users WHERE id=? FOR UPDATE`, user.ID).Scan(&status); err != nil {
		apiError(w, shared.ErrNotFound("account not found"))
		return
	}
	if status == shared.UserBlocked {
		apiError(w, shared.ErrForbidden("blocked accounts cannot activate subscriptions"))
		return
	}
	if status != shared.UserFree && status != shared.UserPro {
		apiError(w, shared.ErrConflict("only Free accounts can activate the free Pro plan"))
		return
	}
	if status == shared.UserFree {
		if _, err := tx.ExecContext(r.Context(), `UPDATE users SET status=? WHERE id=?`, shared.UserPro, user.ID); err != nil {
			apiError(w, shared.ErrInternal("could not activate Pro plan"))
			return
		}
	}
	if err := tx.Commit(); err != nil {
		apiError(w, shared.ErrInternal("could not commit Pro activation"))
		return
	}
	_ = s.db.Log(r.Context(), &shared.LogEntry{
		UserID: &user.ID,
		Action: "subscription_free_plan_activated",
		Details: map[string]interface{}{"plan": in.Plan},
		IP: clientIP(r),
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "plan": in.Plan})
}
