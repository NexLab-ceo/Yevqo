package shared

import "testing"

func TestDeviceAllowanceIsUnlimitedForEveryPlan(t *testing.T) {
	statuses := []string{UserFree, UserCommercial, UserPro, UserAdvanced}
	for _, status := range statuses {
		if got := DeviceLimitFor(status, 1, 0); got < 1<<30 { t.Fatalf("%s device allowance = %d, want unlimited", status, got) }
		if got := DeviceLimitForPlan(status, 1, 1, 0); got < 1<<30 { t.Fatalf("%s configured device allowance = %d, want unlimited", status, got) }
		user := &User{Status: status, MaxDevices: 1}
		if got := user.MaxDevicesTotal(); got < 1<<30 { t.Fatalf("%s total device allowance = %d, want unlimited", status, got) }
	}
}

func TestAdministratorDeviceAllowanceIsUnlimited(t *testing.T) {
	user := &User{Status: UserFree, IsAdmin: true}
	if got := user.MaxDevicesTotal(); got < 1<<30 { t.Fatalf("administrator device allowance = %d, want unlimited", got) }
}

func TestErrBadGatewayUses502(t *testing.T) {
	err := ErrBadGateway("Agent operation failed")
	if err.Code != 502 || err.Message != "Agent operation failed" {
		t.Fatalf("ErrBadGateway = %#v, want HTTP 502 with preserved message", err)
	}
}
