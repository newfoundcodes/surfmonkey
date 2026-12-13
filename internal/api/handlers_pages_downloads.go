package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/newfoundcodes/surfmonkey/internal/browser"
	"github.com/newfoundcodes/surfmonkey/internal/openapi"
)

// DownloadsResponse lists downloads.
type DownloadsResponse struct {
	Downloads []browser.DownloadEntry `json:"downloads" doc:"Downloads."`
}

// registerPageDownloadsRoutes registers the routes of a page for files the page downloaded.
func (s *Server) registerPageDownloadsRoutes(r *Router) {
	dl := []string{"Downloads"}
	P := pagePath

	r.Handle("GET", P+"/downloads", s.handleDownloads, openapi.Op{ID: "listDownloads", Summary: "List downloads", Tags: dl, Responses: []openapi.Resp{{Status: 200, Description: "Downloads.", Body: DownloadsResponse{}}}})
	r.Handle("GET", P+"/downloads/{guid}", s.handleDownload, openapi.Op{ID: "getDownload", Summary: "Get a download", Tags: dl, Responses: []openapi.Resp{{Status: 200, Description: "Download.", Body: browser.DownloadEntry{}}}})
	r.Handle("GET", P+"/downloads/{guid}/file", s.handleDownloadFile, openapi.Op{ID: "getDownloadFile", Summary: "Fetch a downloaded file", Tags: dl, Responses: []openapi.Resp{{Status: 200, Description: "File content.", Binary: true, BinaryTypes: []string{"application/octet-stream"}}, {Status: 413, Description: "The file is larger than limits.maxDownloadBytes.", Body: Problem{}}}})
	r.Handle("DELETE", P+"/downloads/{guid}", s.handleDeleteDownload, openapi.Op{ID: "deleteDownload", Summary: "Delete a downloaded file", Tags: dl, Responses: []openapi.Resp{{Status: 200, Description: "Deleted.", Body: DeleteResult{}}}})
}

func (s *Server) handleDownloads(c *Ctx) error {
	pg, err := c.page()
	if err != nil {
		return err
	}
	return c.OK(DownloadsResponse{Downloads: pg.Downloads()})
}

func (s *Server) download(c *Ctx) (*browser.Page, browser.DownloadEntry, error) {
	pg, err := c.page()
	if err != nil {
		return nil, browser.DownloadEntry{}, err
	}
	d, ok := pg.Download(c.Param("guid"))
	if !ok {
		return nil, browser.DownloadEntry{}, NotFound("download %q not found", c.Param("guid"))
	}
	return pg, d, nil
}

func (s *Server) handleDownload(c *Ctx) error {
	_, d, err := s.download(c)
	if err != nil {
		return err
	}
	return c.OK(d)
}

func (s *Server) downloadPath(pg *browser.Page, d browser.DownloadEntry) (string, error) {
	dir := pg.Session().DownloadDir()
	candidates := []string{d.Path, filepath.Join(dir, d.GUID)}
	for _, p := range candidates {
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(dir, abs)
		if err != nil || strings.HasPrefix(rel, "..") {
			continue
		}
		if st, err := os.Stat(abs); err == nil && !st.IsDir() {
			return abs, nil
		}
	}
	return "", NotFound("downloaded file is not available")
}

func (s *Server) handleDownloadFile(c *Ctx) error {
	pg, d, err := s.download(c)
	if err != nil {
		return err
	}
	if d.State != "completed" {
		return Errorf(http.StatusConflict, "conflict", "download is %s", d.State)
	}
	path, err := s.downloadPath(pg, d)
	if err != nil {
		return err
	}
	st, err := os.Stat(path)
	if err != nil {
		return NotFound("downloaded file is not available")
	}
	if max := s.limits().MaxDownloadBytes; max > 0 && st.Size() > max {
		return Errorf(http.StatusRequestEntityTooLarge, "download_too_large", "download exceeds %d bytes", max)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	name := d.SuggestedFilename
	if name == "" {
		name = d.GUID
	}
	c.W.Header().Set("Content-Type", "application/octet-stream")
	c.W.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, strings.ReplaceAll(name, `"`, "")))
	http.ServeContent(c.W, c.R, name, st.ModTime(), f)
	return nil
}

func (s *Server) handleDeleteDownload(c *Ctx) error {
	pg, d, err := s.download(c)
	if err != nil {
		return err
	}
	if path, err := s.downloadPath(pg, d); err == nil {
		_ = os.Remove(path)
	}
	return c.Deleted("download", d.GUID)
}
