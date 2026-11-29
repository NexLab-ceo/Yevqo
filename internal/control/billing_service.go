package control

import (
	"bytes"
	"context"
	"database/sql"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"veltrix/internal/shared"
)

type billingServiceClient struct { baseURL, secret string; client *http.Client }

func externalBillingConfigured() bool {
	if len(strings.TrimSpace(os.Getenv("YEVQO_BILLING_WEBHOOK_SECRET"))) < 32 {
		return false
	}
	if _, err := newBillingServiceClient(); err != nil {
		return false
	}
	_, err := billingPublicURL()
	return err == nil
}

func billingPublicURL() (string, error) {
	raw := strings.TrimRight(strings.TrimSpace(os.Getenv("YEVQO_PUBLIC_URL")), "/")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("YEVQO_PUBLIC_URL must be an HTTPS origin")
	}
	host := u.Hostname()
	local := host == "localhost" || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", fmt.Errorf("YEVQO_PUBLIC_URL must use HTTPS")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func newBillingServiceClient() (*billingServiceClient, error) {
	raw := strings.TrimRight(strings.TrimSpace(os.Getenv("YEVQO_BILLING_API_URL")), "/")
	secret := strings.TrimSpace(os.Getenv("YEVQO_BILLING_API_SECRET"))
	if len(secret)<32 { return nil, fmt.Errorf("external billing API secret is not configured") }
	u,err:=url.Parse(raw)
	if err!=nil || u.Host=="" || u.User!=nil || u.RawQuery!="" || u.Fragment!="" || u.Path!="" || (u.Scheme!="https" && !(u.Scheme=="http" && (u.Hostname()=="localhost" || net.ParseIP(u.Hostname())!=nil && net.ParseIP(u.Hostname()).IsLoopback()))) {
		return nil, fmt.Errorf("external billing API URL must be an HTTPS origin")
	}
	return &billingServiceClient{baseURL:raw,secret:secret,client:&http.Client{Timeout:12*time.Second}},nil
}

func (c *billingServiceClient) request(ctx context.Context, path string, payload interface{}) (map[string]interface{},error) {
	body,err:=json.Marshal(payload); if err!=nil{return nil,err}
	timestamp:=fmt.Sprint(time.Now().UTC().Unix())
	mac:=hmac.New(sha256.New,[]byte(c.secret)); _,_=mac.Write([]byte(timestamp+".")); _,_=mac.Write(body)
	req,err:=http.NewRequestWithContext(ctx,http.MethodPost,c.baseURL+path,bytes.NewReader(body)); if err!=nil{return nil,err}
	req.Header.Set("Content-Type","application/json")
	req.Header.Set("X-Yevqo-Timestamp",timestamp)
	req.Header.Set("X-Yevqo-Signature",hex.EncodeToString(mac.Sum(nil)))
	resp,err:=c.client.Do(req); if err!=nil{return nil,fmt.Errorf("billing server request failed: %w",err)}
	defer resp.Body.Close()
	response,err:=io.ReadAll(io.LimitReader(resp.Body,32*1024)); if err!=nil{return nil,fmt.Errorf("read billing server response: %w",err)}
	if resp.StatusCode<200 || resp.StatusCode>=300 { return nil,fmt.Errorf("billing server returned HTTP %d",resp.StatusCode) }
	var out map[string]interface{}
	if err=json.Unmarshal(response,&out);err!=nil{return nil,fmt.Errorf("billing server returned invalid JSON")}
	return out,nil
}

func validateBillingRedirect(raw string) (string,error) {
	u,err:=url.Parse(strings.TrimSpace(raw))
	if err!=nil || u.Host=="" || u.User!=nil || u.Fragment!="" || u.Scheme!="https" {
		return "",fmt.Errorf("billing server returned an invalid checkout URL")
	}
	return u.String(),nil
}

func (s *Server) handleSubscriptionCheckout(w http.ResponseWriter,r *http.Request) {
	if r.Method!=http.MethodPost { http.Error(w,"method not allowed",http.StatusMethodNotAllowed);return }
	user:=UserFromContext(r.Context()); if user==nil { apiError(w,shared.ErrUnauthorized("not logged in"));return }
	var in struct { Plan string `json:"plan"` }
	if err:=decodeJSON(r,&in);err!=nil { apiError(w,shared.ErrBadRequest("invalid checkout request"));return }
	in.Plan=strings.ToLower(strings.TrimSpace(in.Plan))
	if in.Plan!="pro" && in.Plan!="advanced" { apiError(w,shared.ErrBadRequest("choose a paid subscription plan"));return }
	var name,currency string; var price int64
	if err:=s.db.conn.QueryRowContext(r.Context(),`SELECT display_name,price_cents,currency FROM subscription_plans WHERE code=?`,in.Plan).Scan(&name,&price,&currency);err!=nil { apiError(w,shared.ErrInternal("could not load subscription price"));return }
	if price<=0 { apiError(w,shared.ErrBadRequest("selected plan is not configured as a paid plan"));return }
	client,err:=newBillingServiceClient();if err!=nil { apiError(w,shared.ErrInternal(err.Error()));return }
	publicURL,err:=billingPublicURL()
	if err!=nil { apiError(w,shared.ErrInternal("YEVQO_PUBLIC_URL is required for subscription checkout"));return }
	returnURL:=publicURL+"/profile"
	result,err:=client.request(r.Context(),"/v1/checkout-sessions",map[string]interface{}{"account_id":user.ID,"email":user.Email,"username":user.Username,"plan_code":in.Plan,"plan_name":name,"amount_cents":price,"currency":currency,"success_url":returnURL+"?billing=success","cancel_url":returnURL+"?billing=cancel"})
	if err!=nil { apiError(w,shared.ErrBadRequest("could not create checkout session: "+err.Error()));return }
	checkoutURL,err:=validateBillingRedirect(fmt.Sprint(result["checkout_url"]));if err!=nil { apiError(w,shared.ErrInternal(err.Error()));return }
	writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"checkout_url":checkoutURL,"session_id":result["session_id"]})
}

func (s *Server) handleSubscriptionPortal(w http.ResponseWriter,r *http.Request) {
	if r.Method!=http.MethodPost { http.Error(w,"method not allowed",http.StatusMethodNotAllowed);return }
	user:=UserFromContext(r.Context());if user==nil {apiError(w,shared.ErrUnauthorized("not logged in"));return}
	var customerID string
	err:=s.db.conn.QueryRowContext(r.Context(),`SELECT external_customer_id FROM user_subscriptions WHERE user_id=? AND external_customer_id IS NOT NULL ORDER BY updated_at DESC LIMIT 1`,user.ID).Scan(&customerID)
	if err!=nil {apiError(w,shared.ErrNotFound("no external billing customer is linked to this account"));return}
	client,err:=newBillingServiceClient();if err!=nil {apiError(w,shared.ErrInternal(err.Error()));return}
	publicURL,err:=billingPublicURL()
	if err!=nil { apiError(w,shared.ErrInternal("YEVQO_PUBLIC_URL is required for the customer portal"));return }
	result,err:=client.request(r.Context(),"/v1/customer-portal-sessions",map[string]interface{}{"account_id":user.ID,"customer_id":customerID,"return_url":publicURL+"/profile"})
	if err!=nil {apiError(w,shared.ErrBadRequest("could not create billing portal session: "+err.Error()));return}
	portalURL,err:=validateBillingRedirect(fmt.Sprint(result["portal_url"]));if err!=nil {apiError(w,shared.ErrInternal(err.Error()));return}
	writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"portal_url":portalURL})
}

func (s *Server) handleCurrentSubscription(w http.ResponseWriter,r *http.Request) {
	if r.Method!=http.MethodGet {http.Error(w,"method not allowed",http.StatusMethodNotAllowed);return}
	user:=UserFromContext(r.Context());if user==nil {apiError(w,shared.ErrUnauthorized("not logged in"));return}
	var plan,status,provider,customerID,subscriptionID string
	var periodStart,periodEnd sql.NullTime
	var cancelAtEnd bool
	err:=s.db.conn.QueryRowContext(r.Context(),`SELECT plan_code,status,provider,COALESCE(external_customer_id,''),external_subscription_id,current_period_start,current_period_end,cancel_at_period_end FROM user_subscriptions WHERE user_id=? ORDER BY updated_at DESC LIMIT 1`,user.ID).Scan(&plan,&status,&provider,&customerID,&subscriptionID,&periodStart,&periodEnd,&cancelAtEnd)
	if err==sql.ErrNoRows {writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"subscription":nil});return}
	if err!=nil {apiError(w,shared.ErrInternal("could not load current subscription"));return}
	out:=map[string]interface{}{"plan":plan,"status":status,"provider":provider,"customer_id":customerID,"subscription_id":subscriptionID,"cancel_at_period_end":cancelAtEnd}
	if periodStart.Valid {out["current_period_start"]=periodStart.Time}
	if periodEnd.Valid {out["current_period_end"]=periodEnd.Time}
	writeJSON(w,http.StatusOK,map[string]interface{}{"ok":true,"subscription":out})
}

