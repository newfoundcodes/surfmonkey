package api

import (
	"reflect"
	"strings"
)

// registerRoutes wires every endpoint group and documents auxiliary schemas.
func (s *Server) registerRoutes() {
	r := s.router
	s.registerSystemRoutes(r)
	s.registerQuotaRoutes(r)
	s.registerTokenRoutes(r)
	s.registerScriptRoutes(r)
	s.registerPprofRoutes(r)
	s.registerOneShotRoutes(r)
	s.registerSessionRoutes(r)
	s.registerPageRoutes(r)
	s.registerWebSocketRoute(r)
	s.registerJobRoutes(r)
	s.registerReferenceRoutes(r)
	s.registerAdminRoutes(r)

	// Document the parameter schema of every automation step so the catalogue
	// at /api/v1/reference/actions can point at it.
	defs := s.stepDefs()
	for _, name := range s.stepTypes() {
		def := defs[name]
		if def.Params == nil {
			continue
		}
		t := reflect.TypeOf(def.Params)
		if t.Name() != "" && !strings.HasSuffix(t.Name(), "Params") {
			r.spec.Gen.SchemaFor(t)
			continue
		}
		r.spec.Gen.Register(schemaNameFor(name), def.Params)
	}
	// Describe the Step schema itself.
	if step, ok := r.spec.Gen.Components.Get("Step"); ok && step != nil {
		step.Description = "One automation step. Besides type, name, optional and timeout each step accepts the parameters of its type; the schema of each type is listed under components.schemas as Step<Type>Params or as the matching page endpoint request (ClickOptions, TypeOptions, ...). Call GET /api/v1/reference/actions for the catalogue."
		step.AdditionalProperties = true
		if p, ok := step.Properties.Get("type"); ok && p != nil {
			for _, name := range s.stepTypes() {
				p.Enum = append(p.Enum, name)
			}
		}
	}
}
