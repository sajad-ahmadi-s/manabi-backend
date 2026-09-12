package admin

import (
	"testing"
	"time"
)

func TestStaffRoleValidity(t *testing.T) {
	if !StaffRoleAdmin.Valid() || !StaffRoleSuperAdmin.Valid() {
		t.Fatal("supported staff roles must be valid")
	}
	if StaffRole("organizer").Valid() {
		t.Fatal("mobile account role must not grant staff access")
	}
}

func TestValidateStaffPassword(t *testing.T) {
	tests := []struct {
		name     string
		password string
		wantErr  bool
	}{
		{name: "valid", password: "AzmoonAdmin2026", wantErr: false},
		{name: "too short", password: "Admin2026", wantErr: true},
		{name: "no digit", password: "AzmoonAdminOnly", wantErr: true},
		{name: "has space", password: "Azmoon Admin2026", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateStaffPassword(test.password)
			if (err != nil) != test.wantErr {
				t.Fatalf("validateStaffPassword(%q) error = %v, wantErr %v", test.password, err, test.wantErr)
			}
		})
	}
}

func TestStandardSubscription(t *testing.T) {
	startsAt := time.Date(2026, 9, 12, 17, 30, 0, 0, time.FixedZone("Tehran", 3*60*60+30*60))
	subscription := standardSubscription("7fd88d19-f32f-4c87-a2fd-83069a183cd0", startsAt)

	if subscription.OrganizerID != "7fd88d19-f32f-4c87-a2fd-83069a183cd0" {
		t.Fatalf("OrganizerID = %q", subscription.OrganizerID)
	}
	if subscription.Status != "active" {
		t.Fatalf("Status = %q, want active", subscription.Status)
	}
	if !subscription.PeriodStartsAt.Equal(startsAt.UTC()) {
		t.Fatalf("PeriodStartsAt = %v, want %v", subscription.PeriodStartsAt, startsAt.UTC())
	}
	if !subscription.PeriodEndsAt.Equal(startsAt.UTC().AddDate(0, 0, 365)) {
		t.Fatalf("PeriodEndsAt = %v, want a 365-day term", subscription.PeriodEndsAt)
	}
	if subscription.ActiveExamLimit != 10 || subscription.MainParticipantLimit != 1000 || subscription.PublicationLimit != 10 || subscription.StorageLimitBytes != 1<<30 {
		t.Fatalf("standard limits = %#v", subscription)
	}
}

func TestProfileSubscriptionState(t *testing.T) {
	now := time.Date(2026, 9, 12, 17, 30, 0, 0, time.UTC)
	tests := []struct {
		name         string
		subscription *Subscription
		want         string
	}{
		{name: "missing", want: "No subscription"},
		{
			name: "active",
			subscription: &Subscription{
				Status:         "active",
				PeriodStartsAt: now.Add(-time.Hour),
				PeriodEndsAt:   now.Add(time.Hour),
			},
			want: "Active",
		},
		{
			name: "expired",
			subscription: &Subscription{
				Status:         "active",
				PeriodStartsAt: now.Add(-2 * time.Hour),
				PeriodEndsAt:   now,
			},
			want: "Outside active period",
		},
		{
			name: "inactive status",
			subscription: &Subscription{
				Status:         "suspended",
				PeriodStartsAt: now.Add(-time.Hour),
				PeriodEndsAt:   now.Add(time.Hour),
			},
			want: "Inactive",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := profileSubscriptionState(test.subscription, now); got != test.want {
				t.Fatalf("profileSubscriptionState() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestValidStaffAccount(t *testing.T) {
	if !validStaffAccount("admin@example.com") {
		t.Fatal("validStaffAccount() = false, want valid email")
	}
	if validStaffAccount("admin @example.com") || validStaffAccount("admin@example") {
		t.Fatal("validStaffAccount() accepted malformed email")
	}
}
