package control

import (
	"strings"
	"testing"
)

func TestBillingPublicURLValidation(t *testing.T) {
	tests := []struct { name, value string; wantOK bool }{
		{"https origin", "https://app.example.com", true},
		{"https origin with slash", "https://app.example.com/", true},
		{"loopback development", "http://127.0.0.1:8080", true},
		{"empty", "", false},
		{"public http", "http://app.example.com", false},
		{"path", "https://app.example.com/panel", false},
		{"query", "https://app.example.com/?next=x", false},
		{"userinfo", "https://user:pass@app.example.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("YEVQO_PUBLIC_URL", tt.value)
			got, err := billingPublicURL()
			if (err == nil) != tt.wantOK { t.Fatalf("billingPublicURL() error = %v, wantOK %v", err, tt.wantOK) }
			if err == nil && strings.HasSuffix(got, "/") { t.Fatalf("public URL should not retain trailing slash: %q", got) }
		})
	}
}

func TestExternalBillingConfiguredRequiresValidOriginsAndSecrets(t *testing.T) {
	t.Setenv("YEVQO_BILLING_API_URL", "https://billing.example.com")
	t.Setenv("YEVQO_BILLING_API_SECRET", strings.Repeat("a", 32))
	t.Setenv("YEVQO_BILLING_WEBHOOK_SECRET", strings.Repeat("b", 32))
	t.Setenv("YEVQO_PUBLIC_URL", "https://app.example.com")
	if !externalBillingConfigured() { t.Fatal("expected valid external billing configuration to be ready") }
	t.Setenv("YEVQO_BILLING_API_URL", "http://billing.example.com")
	if externalBillingConfigured() { t.Fatal("invalid billing API origin must not be reported as ready") }
	t.Setenv("YEVQO_BILLING_API_URL", "https://billing.example.com")
	t.Setenv("YEVQO_PUBLIC_URL", "")
	if externalBillingConfigured() { t.Fatal("missing public URL must not be reported as ready") }
}

func TestBillingServiceClientOriginValidation(t *testing.T) {
	t.Setenv("YEVQO_BILLING_API_SECRET", strings.Repeat("s", 32))
	for _, raw := range []string{"https://billing.example.com", "http://localhost:9000", "http://127.0.0.1:9000"} {
		t.Setenv("YEVQO_BILLING_API_URL", raw)
		if _, err := newBillingServiceClient(); err != nil { t.Errorf("valid origin %q rejected: %v", raw, err) }
	}
	for _, raw := range []string{"", "http://billing.example.com", "https://billing.example.com/path", "https://user:pass@billing.example.com", "https://billing.example.com/?x=1"} {
		t.Setenv("YEVQO_BILLING_API_URL", raw)
		if _, err := newBillingServiceClient(); err == nil { t.Errorf("invalid origin %q accepted", raw) }
	}
}

func TestValidateBillingRedirectRequiresHTTPS(t *testing.T) {
	for _, raw := range []string{"https://payments.example.com/checkout/123", "https://checkout.stripe.com/session"} {
		if _, err := validateBillingRedirect(raw); err != nil { t.Errorf("valid redirect %q rejected: %v", raw, err) }
	}
	for _, raw := range []string{"", "http://payments.example.com/checkout", "https://user:pass@payments.example.com/checkout", "https://payments.example.com/checkout#fragment", "//payments.example.com/checkout"} {
		if _, err := validateBillingRedirect(raw); err == nil { t.Errorf("invalid redirect %q accepted", raw) }
	}
}
