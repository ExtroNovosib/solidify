package analyzer

import "testing"

func TestCheckISPUnusedDependency_CrossPackageFieldTransfers(t *testing.T) {
	root := t.TempDir()
	writeModuleFixture(t, root, map[string]string{
		"application/app.go": `package application

type PlanPolicy interface {
	CheckCustomLabel()
	MaxReservedAddresses() int
}

type ReservationDeps struct { Limits, Fallback, Unused PlanPolicy }

func NewReservationApp(d *ReservationDeps) {
	d.Limits.CheckCustomLabel()
	_ = d.Limits.MaxReservedAddresses()
	d.Fallback.CheckCustomLabel()
}
`,
		"wiring/module.go": `package wiring

import "tempmod/application"

type ModuleOptions struct { Limits, Fallback, Forwarded, Local application.PlanPolicy }
type runner struct { unread application.PlanPolicy }

func (r *runner) Run() {}

func Prepare(o ModuleOptions) *runner {
	d := &application.ReservationDeps{Limits: o.Limits, Unused: o.Forwarded}
	d.Fallback = o.Fallback
	application.NewReservationApp(d)
	return &runner{unread: o.Local}
}
`,
	})
	issues, _, _ := runAllChecks(t, root, calibrationISPConfig())
	got := issuesWithCheck(issues, CheckISPUnusedDependency)
	want := map[string]bool{"ModuleOptions.Local": true, "ReservationDeps.Unused": true}
	for _, issue := range got {
		field := issueIdentityField(issue.Evidence)
		if !want[field] {
			t.Errorf("unexpected unused field %s", field)
		}
		delete(want, field)
	}
	for field := range want {
		t.Errorf("missing unused field %s", field)
	}
}
