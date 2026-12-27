package auth

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
)

func TestRequire(t *testing.T) {
	if _, err := Require(context.Background(), perms.Settings); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("no principal: %v", err)
	}
	tm := withPrincipal(context.Background(), &Principal{Role: "transport_manager", Client: ClientWeb})
	if _, err := Require(tm, perms.Settings); !errors.Is(err, ErrForbidden) {
		t.Fatalf("tm settings: %v", err)
	}
	if p, err := Require(tm, perms.Settings, perms.Transport); err != nil || p.Role != "transport_manager" {
		t.Fatalf("tm settings|transport: %v", err)
	}
	ownerOnApp := withPrincipal(context.Background(), &Principal{Role: "owner", Client: ClientDriverApp})
	if _, err := Require(ownerOnApp, perms.Settings); !errors.Is(err, ErrForbidden) {
		t.Fatalf("owner on driver app: %v", err)
	}
}

func TestRequireWrite(t *testing.T) {
	owner := withPrincipal(context.Background(), &Principal{Role: "owner", Client: ClientWeb})
	if _, err := RequireWrite(owner, perms.Settings); err != nil {
		t.Fatalf("owner: %v", err)
	}
	ro := withPrincipal(context.Background(), &Principal{Role: "owner", Client: ClientWeb, ReadOnly: true})
	if _, err := RequireWrite(ro, perms.Settings); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only owner: %v", err)
	}
	roTM := withPrincipal(context.Background(), &Principal{Role: "transport_manager", Client: ClientWeb, ReadOnly: true})
	if _, err := RequireWrite(roTM, perms.Settings); !errors.Is(err, ErrForbidden) {
		t.Fatalf("read-only tm: permission first, got %v", err)
	}
}

func TestScopeAndAllCampuses(t *testing.T) {
	c := int64(7)
	scoped, all := &Principal{CampusID: &c}, &Principal{}
	if !errors.Is(scoped.RequireAllCampuses(), ErrAllCampuses) || all.RequireAllCampuses() != nil {
		t.Fatal("RequireAllCampuses")
	}
	if scoped.Scope() != &c || all.Scope() != nil {
		t.Fatal("Scope")
	}
	if got := (&Principal{Role: "admin", Client: ClientWeb}).Permissions(); !slices.Equal(got,
		[]string{perms.Live, perms.Reports, perms.Settings, perms.Transport}) {
		t.Fatalf("Permissions: %v", got)
	}
}

func TestMeFromInstitutionKind(t *testing.T) {
	if got := meFrom(&Principal{TenantID: 1, TenantCode: "dps", TenantName: "DPS"}).School.InstitutionKind; got != "school" {
		t.Fatalf("empty institution kind = %q, want school", got)
	}
	for _, kind := range []string{"school", "university", "trust"} {
		if got := meFrom(&Principal{TenantID: 1, TenantInstitutionKind: kind}).School.InstitutionKind; got != kind {
			t.Fatalf("institution kind = %q, want %q", got, kind)
		}
	}
}
