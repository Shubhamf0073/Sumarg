package settings

import (
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/money"
)

func ptr[T any](v T) *T { return &v }

func TestNormalizeSchoolDays(t *testing.T) {
	tests := []struct {
		name string
		in   []int32
		want []int32
		ok   bool
	}{
		{name: "sorted subset", in: []int32{1, 2, 3, 4, 5}, want: []int32{1, 2, 3, 4, 5}, ok: true},
		{name: "unsorted normalized", in: []int32{6, 1, 3}, want: []int32{1, 3, 6}, ok: true},
		{name: "all days", in: []int32{7, 6, 5, 4, 3, 2, 1}, want: []int32{1, 2, 3, 4, 5, 6, 7}, ok: true},
		{name: "empty", in: []int32{}, ok: false},
		{name: "duplicate", in: []int32{1, 2, 2}, ok: false},
		{name: "zero", in: []int32{0, 1}, ok: false},
		{name: "eight", in: []int32{1, 8}, ok: false},
		{name: "too many", in: []int32{1, 2, 3, 4, 5, 6, 7, 1}, ok: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := normalizeSchoolDays(tc.in)
			if ok != tc.ok {
				t.Fatalf("normalizeSchoolDays(%v) ok=%v, want %v", tc.in, ok, tc.ok)
			}
			if ok && !slices.Equal(got, tc.want) {
				t.Fatalf("normalizeSchoolDays(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestMergeAndValidateBounds(t *testing.T) {
	base := defaultSettings()
	base.LiveLocation = true
	base.PhotoOnTap = true

	tests := []struct {
		name string
		in   SettingsUpdate
		code string
	}{
		{name: "version zero", in: SettingsUpdate{Version: ptr[int32](0)}, code: "value_invalid"},
		{name: "approach low", in: SettingsUpdate{ApproachMinutes: ptr[int32](0)}, code: "value_invalid"},
		{name: "approach high", in: SettingsUpdate{ApproachMinutes: ptr[int32](31)}, code: "value_invalid"},
		{name: "delay low", in: SettingsUpdate{DelayAlertMinutes: ptr[int32](2)}, code: "value_invalid"},
		{name: "delay high", in: SettingsUpdate{DelayAlertMinutes: ptr[int32](61)}, code: "value_invalid"},
		{name: "speed low", in: SettingsUpdate{SpeedLimitKmph: ptr[int32](19)}, code: "value_invalid"},
		{name: "speed high", in: SettingsUpdate{SpeedLimitKmph: ptr[int32](81)}, code: "value_invalid"},
		{name: "school days empty", in: SettingsUpdate{SchoolDays: []int32{}}, code: "value_invalid"},
		{name: "school days duplicate", in: SettingsUpdate{SchoolDays: []int32{1, 1}}, code: "value_invalid"},
		{name: "school days range", in: SettingsUpdate{SchoolDays: []int32{1, 9}}, code: "value_invalid"},
		{name: "position retention low", in: SettingsUpdate{PositionRetentionDays: ptr[int32](6)}, code: "value_invalid"},
		{name: "position retention high", in: SettingsUpdate{PositionRetentionDays: ptr[int32](91)}, code: "value_invalid"},
		{name: "photo retention low", in: SettingsUpdate{PhotoRetentionDays: ptr[int32](0)}, code: "value_invalid"},
		{name: "photo retention high", in: SettingsUpdate{PhotoRetentionDays: ptr[int32](91)}, code: "value_invalid"},
		{name: "work order negative", in: SettingsUpdate{WorkOrderApprovalPaise: ptr(money.Paise(-1))}, code: "value_invalid"},
		{name: "work order too high", in: SettingsUpdate{WorkOrderApprovalPaise: ptr(maxWorkOrderApprovalPaise + 1)}, code: "value_invalid"},
		{name: "service days low", in: SettingsUpdate{DefaultServiceIntervalDays: ptr[int32](6)}, code: "value_invalid"},
		{name: "service days high", in: SettingsUpdate{DefaultServiceIntervalDays: ptr[int32](731)}, code: "value_invalid"},
		{name: "service km low", in: SettingsUpdate{DefaultServiceIntervalKm: ptr[int32](499)}, code: "value_invalid"},
		{name: "service km high", in: SettingsUpdate{DefaultServiceIntervalKm: ptr[int32](50001)}, code: "value_invalid"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mergeAndValidate(base, tc.in)
			var he *httpx.Error
			if !errors.As(err, &he) || he.Status != http.StatusUnprocessableEntity || he.Code != tc.code {
				t.Fatalf("mergeAndValidate(%s) err=%v, want 422 %s", tc.name, err, tc.code)
			}
		})
	}

	// Partial update preserves unrelated fields and read-only switches.
	next, err := mergeAndValidate(base, SettingsUpdate{
		ApproachMinutes:            ptr[int32](1),
		DelayAlertMinutes:          ptr[int32](60),
		SpeedLimitKmph:             ptr[int32](80),
		SchoolDays:                 []int32{6, 2, 4},
		NotifyTripStarted:          ptr(false),
		PhotoRetentionDays:         ptr[int32](1),
		PositionRetentionDays:      ptr[int32](90),
		WorkOrderApprovalPaise:     ptr(money.Paise(0)),
		DefaultServiceIntervalDays: ptr[int32](730),
		DefaultServiceIntervalKm:   ptr[int32](50000),
	})
	if err != nil {
		t.Fatalf("valid boundary update failed: %v", err)
	}
	if next.ApproachMinutes != 1 || next.DelayAlertMinutes != 60 || next.SpeedLimitKmph != 80 {
		t.Fatalf("unexpected thresholds: %+v", next)
	}
	if !slices.Equal(next.SchoolDays, []int32{2, 4, 6}) {
		t.Fatalf("school_days = %v, want [2 4 6]", next.SchoolDays)
	}
	if next.NotifyTripStarted || !next.NotifyApproaching || !next.NotifyBoarded || !next.NotifyAlighted ||
		!next.NotifyArrivedSchool || !next.NotifyDelay || next.SMSFallback {
		t.Fatalf("unexpected notification flags: %+v", next)
	}
	if next.PositionRetentionDays != 90 || next.PhotoRetentionDays != 1 ||
		next.WorkOrderApprovalPaise != 0 || next.DefaultServiceIntervalDays != 730 ||
		next.DefaultServiceIntervalKm != 50000 {
		t.Fatalf("unexpected retention/maintenance values: %+v", next)
	}
	nextMax, err := mergeAndValidate(base, SettingsUpdate{WorkOrderApprovalPaise: ptr(maxWorkOrderApprovalPaise)})
	if err != nil || nextMax.WorkOrderApprovalPaise != maxWorkOrderApprovalPaise {
		t.Fatalf("max work_order_approval_paise update = (%v, %v), want %d", nextMax.WorkOrderApprovalPaise, err, maxWorkOrderApprovalPaise)
	}
	if !next.LiveLocation || !next.PhotoOnTap || next.StudentLoginEnabled != base.StudentLoginEnabled {
		t.Fatalf("partial update clobbered untouched/read-only fields: %+v", next)
	}
}

func TestDiffSettings(t *testing.T) {
	before := defaultSettings()
	after := before
	after.ApproachMinutes = 8
	after.SchoolDays = []int32{1, 2, 3, 4, 5, 6}
	after.SMSFallback = true
	after.WorkOrderApprovalPaise = 750000

	b, a, fields := diffSettings(before, after)
	want := []string{"approach_minutes", "school_days", "sms_fallback", "work_order_approval_paise"}
	if !slices.Equal(fields, want) {
		t.Fatalf("diff fields = %v, want %v", fields, want)
	}
	if b["approach_minutes"] != int32(5) || a["approach_minutes"] != int32(8) {
		t.Fatalf("approach diff = %v -> %v", b["approach_minutes"], a["approach_minutes"])
	}
	if b["sms_fallback"] != false || a["sms_fallback"] != true {
		t.Fatalf("sms_fallback diff = %v -> %v", b["sms_fallback"], a["sms_fallback"])
	}
	if b["work_order_approval_paise"] != money.Paise(500000) || a["work_order_approval_paise"] != money.Paise(750000) {
		t.Fatalf("paise diff = %v -> %v", b["work_order_approval_paise"], a["work_order_approval_paise"])
	}
	if _, exists := b["speed_limit_kmph"]; exists {
		t.Fatalf("unchanged field leaked into diff: %v", b)
	}
}
