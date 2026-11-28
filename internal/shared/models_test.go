package shared

import "testing"

func TestMaxDevicesTotalFreePlanIsAlwaysOnePhone(t *testing.T) {
	user := &User{Status: UserFree, MaxDevices: 1, BonusDevices: 0}
	if got := user.MaxDevicesTotal(); got != 1 { t.Fatalf("Free limit = %d, want 1", got) }

	// Referral bonuses and stale database values must never raise the Free cap.
	user.MaxDevices = 5
	user.BonusDevices = 10
	if got := user.MaxDevicesTotal(); got != 1 { t.Fatalf("Free limit with bonuses = %d, want 1", got) }
}

func TestMaxDevicesTotalCommercialPlanUsesAllowance(t *testing.T) {
	user := &User{Status: UserCommercial, MaxDevices: 3, BonusDevices: 2}
	if got := user.MaxDevicesTotal(); got != 5 { t.Fatalf("Commercial limit = %d, want 5", got) }
}

func TestMaxDevicesTotalHasSafeMinimum(t *testing.T) {
	user := &User{Status: UserCommercial}
	if got := user.MaxDevicesTotal(); got != 1 { t.Fatalf("minimum limit = %d, want 1", got) }
}

func TestMaxDevicesTotalProPlanIsUnlimited(t *testing.T) {
	user := &User{Status: UserPro, MaxDevices: 1, BonusDevices: 0}
	if got := user.MaxDevicesTotal(); got < 1<<30 {
		t.Fatalf("Pro allowance = %d, want effectively unlimited", got)
	}
}

func TestMaxDevicesTotalAdministratorIsUnlimited(t *testing.T) {
	user := &User{Status: UserFree, IsAdmin: true, MaxDevices: 1}
	if got := user.MaxDevicesTotal(); got < 1<<30 {
		t.Fatalf("administrator allowance = %d, want effectively unlimited", got)
	}
}

func TestMaxDevicesTotalAdvancedPlanIsUnlimited(t *testing.T) {
	user := &User{Status: UserAdvanced, MaxDevices: 1, BonusDevices: 0}
	if got := user.MaxDevicesTotal(); got < 1<<30 {
		t.Fatalf("Advanced allowance = %d, want effectively unlimited", got)
	}
}


func TestDeviceLimitForPlanUsesConfiguredLimits(t *testing.T) {
	if got := DeviceLimitForPlan(UserFree, 2, 1, 10); got != 2 {
		t.Fatalf("configured Free limit = %d, want 2", got)
	}
	if got := DeviceLimitForPlan(UserPro, 3, 1, 2); got != 5 {
		t.Fatalf("configured Pro limit with bonuses = %d, want 5", got)
	}
	if got := DeviceLimitForPlan(UserAdvanced, -1, 1, 0); got < 1<<30 {
		t.Fatalf("unlimited plan limit = %d, want effectively unlimited", got)
	}
	if got := DeviceLimitForPlan(UserPro, 0, 1, 0); got != 1 {
		t.Fatalf("safe minimum = %d, want 1", got)
	}
}
