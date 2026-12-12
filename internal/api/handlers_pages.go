package api

// registerPageRoutes registers every route of a page. The routes of each domain are next to their handlers, in
// handlers_pages_<domain>.go.
func (s *Server) registerPageRoutes(r *Router) {
	s.registerPageNavigationRoutes(r)
	s.registerPageCaptureRoutes(r)
	s.registerPageDOMRoutes(r)
	s.registerPageInputRoutes(r)
	s.registerPageEmulationRoutes(r)
	s.registerPageNetworkRoutes(r)
	s.registerPageStorageRoutes(r)
	s.registerPageConsoleRoutes(r)
	s.registerPageDownloadsRoutes(r)
	s.registerPageScriptingRoutes(r)
	s.registerPageEventRoutes(r)
	s.registerPageDiagnosticsRoutes(r)
}
