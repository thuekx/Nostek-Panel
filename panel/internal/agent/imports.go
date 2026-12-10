package agent

// Imports for programs built on the panel (EXT-07): one archive staged on the agent, scanned once, then used to
// fill websites.

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
)

// Import is one staged archive (state scanning, ready or failed).
type Import struct {
	ID      string      `json:"id"`
	Size    int64       `json:"size"`
	Created int64       `json:"created"`
	State   string      `json:"state"`
	Error   string      `json:"error"`
	Scan    *ImportScan `json:"scan"`
}

// ImportScan is what a staged archive holds.
type ImportScan struct {
	Sites []ImportFound `json:"sites"`
	Dumps []string      `json:"dumps"`
	Email string        `json:"email"`
}

// ImportFound is one website folder of a staged archive.
type ImportFound struct {
	Domain  string `json:"domain"`
	Root    string `json:"root"`
	Kind    string `json:"kind"`
	Version string `json:"version"`
	Dump    string `json:"dump"`
}

// ImportFill fills a website from a staged archive.
type ImportFill struct {
	Import string   `json:"import"`
	Root   string   `json:"root"`
	Dump   string   `json:"dump,omitempty"`
	Skip   []string `json:"skip,omitempty"`
}

// NewImport streams an archive to the agent's staging area; the scan starts at once.
func (c *Client) NewImport(ctx context.Context, body io.Reader) (Import, error) {
	var v Import
	resp, err := c.stream(ctx, "POST", "/v1/imports", body)
	if err != nil {
		return v, err
	}
	defer resp.Body.Close()
	return v, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v)
}

// ImportStatus reads a staged archive and its scan.
func (c *Client) ImportStatus(ctx context.Context, id string) (Import, error) {
	var v Import
	return v, c.call(ctx, "GET", "/v1/imports/"+url.PathEscape(id), nil, &v)
}

// DropImport removes a staged archive.
func (c *Client) DropImport(ctx context.Context, id string) error {
	return c.call(ctx, "POST", "/v1/imports/"+url.PathEscape(id)+"/drop", nil, nil)
}

// FillSite fills a website from a staged archive and returns the job.
func (c *Client) FillSite(ctx context.Context, site string, f ImportFill) (string, error) {
	var v struct {
		Job string `json:"job"`
	}
	return v.Job, c.call(ctx, "POST", "/v1/sites/"+url.PathEscape(site)+"/fill", f, &v)
}
