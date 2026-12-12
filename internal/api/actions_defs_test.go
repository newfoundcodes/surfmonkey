package api

import "testing"

// The steps are defined by domain, and the catalogue is a map: a name that two files define would quietly replace
// the other definition, and a step without a description or a function to run would only show when it was used.
func TestEveryStepIsDefinedOnceAndWholly(t *testing.T) {
	seen := map[string]string{}
	for _, domain := range stepDomains {
		steps := domain.steps()
		if len(steps) == 0 {
			t.Errorf("the %s domain defines no step", domain.name)
		}
		for _, d := range steps {
			if d.Name == "" || d.Description == "" || d.run == nil {
				t.Errorf("a step of the %s domain is not whole: %+v", domain.name, d)
			}
			if other, dup := seen[d.Name]; dup {
				t.Errorf("the step %q is defined in the %s domain and in the %s domain", d.Name, other, domain.name)
			}
			seen[d.Name] = domain.name
		}
	}
	if defs := newTestServer(t, nil).stepDefs(); len(defs) != len(seen) {
		t.Errorf("the catalogue has %d steps and the domains define %d", len(defs), len(seen))
	}
}
