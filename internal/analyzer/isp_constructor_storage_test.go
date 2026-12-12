package analyzer

import "testing"

func TestConstructorRoleMultipleStoredFields(t *testing.T) {
	const declarations = `package p
type Reservations interface { Reserve(); Reject() }
type Settlements interface { Bind(); Observe() }
type Store interface { Reservations; Settlements }
type Controller struct { reservations Reservations; settlements Settlements }
type ReservationHolder struct { reservations Reservations }
type SettlementHolder struct { settlements Settlements }
`
	for _, tt := range []struct {
		name string
		body string
		want int
	}{
		{"different interfaces", `func NewController(s Store) *Controller { return &Controller{reservations: s, settlements: s} }`, 0},
		{"alias and positional", `func NewController(s Store) *Controller { alias := s; return &Controller{alias, s} }`, 0},
		{"separate literals", `func NewController(s Store) (*ReservationHolder, *SettlementHolder) { return &ReservationHolder{s}, &SettlementHolder{s} }`, 0},
		{"single field", `func NewController(s Store) *ReservationHolder { return &ReservationHolder{s} }`, 1},
		{"independent parameters", `func NewController(s Store, other Settlements) *Controller { return &Controller{reservations: s, settlements: other} }`, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fset, files := parseSource(t, declarations+tt.body)
			issues := checkISPConstructorRoles(fset, files, typeCheckSource(t, fset, files), nil)
			if len(issues) != tt.want {
				t.Fatalf("got %d issues, want %d: %+v", len(issues), tt.want, issues)
			}
		})
	}
}
