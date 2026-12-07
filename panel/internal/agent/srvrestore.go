package agent

// Restore of a server backup from the panel (BAK-04).

import (
	"context"
	"io"
	"net/url"
)

// RestoreFile is the server backup waiting for a restore.
type RestoreFile struct {
	Source string `json:"source"`
	Size   int64  `json:"size"`
	Added  int64  `json:"added"`
}

// ServerSite is one website of a server backup.
type ServerSite struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
	App    string `json:"app"`
	Engine string `json:"engine"`
	Bytes  int64  `json:"bytes"`
}

// ServerManifest is what a checked server backup holds.
type ServerManifest struct {
	Created  int64        `json:"created"`
	Host     string       `json:"host"`
	Agent    string       `json:"agent"`
	Panel    string       `json:"panel"`
	Sites    []ServerSite `json:"sites"`
	Skipped  []string     `json:"skipped"`
	AlertKey bool         `json:"alert_key"`
	Ext      []string     `json:"ext"` // EXT-06: files of a program built on the panel, restored next to its database
}

// RestorePlanSite says what a restore does with one website.
type RestorePlanSite struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
	App    string `json:"app"`
	Engine string `json:"engine"`
	Action string `json:"action"` // restore | skip-native
}

// SiteResult is what a restore did with one website.
type SiteResult struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
	Result string `json:"result"` // restored | skipped | failed
	Note   string `json:"note"`
}

// RestoreResult is the last restore started from the panel.
type RestoreResult struct {
	At       int64        `json:"at"`
	Source   string       `json:"source"`
	Host     string       `json:"host"`
	Made     int64        `json:"made"`
	Panel    string       `json:"panel"`
	PanelOK  bool         `json:"panel_ok"`
	PanelMsg string       `json:"panel_msg"`
	Aside    string       `json:"aside"`
	Sites    []SiteResult `json:"sites"`
	Noted    bool         `json:"noted"`
}

// RestoreView is the restore part of the server backup page.
type RestoreView struct {
	File     *RestoreFile      `json:"file"`
	Checked  bool              `json:"checked"`
	Until    int64             `json:"until"`
	Manifest *ServerManifest   `json:"manifest"`
	Plan     []RestorePlanSite `json:"plan"`
	Sites    int               `json:"sites"`
	Blockers []string          `json:"blockers"`
	Free     int64             `json:"free"`
	Job      *Job              `json:"job"`
	Last     *RestoreResult    `json:"last"`
}

// DestFile is one server backup at a destination.
type DestFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// RestoreStatus reads the restore state; panelVersion is this panel's release.
func (c *Client) RestoreStatus(ctx context.Context, panelVersion string) (RestoreView, error) {
	var v RestoreView
	return v, c.call(ctx, "GET", "/v1/server-restore?panel_version="+url.QueryEscape(panelVersion), nil, &v)
}

// RestoreUpload streams a server backup to the agent for a restore.
func (c *Client) RestoreUpload(ctx context.Context, name string, body io.Reader) error {
	resp, err := c.stream(ctx, "PUT", "/v1/server-restore/file?name="+url.QueryEscape(name), body)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// ClearRestore removes the waiting file.
func (c *Client) ClearRestore(ctx context.Context) error {
	return c.call(ctx, "POST", "/v1/server-restore/clear", nil, nil)
}

// DestBackups lists the server backups at a destination, newest first.
func (c *Client) DestBackups(ctx context.Context, dest string) ([]DestFile, error) {
	var v struct {
		Backups []DestFile `json:"backups"`
	}
	return v.Backups, c.call(ctx, "GET", "/v1/backup-plan/dests/"+url.PathEscape(dest)+"/backups", nil, &v)
}

// StartRestoreFetch copies a server backup from a destination to the server.
func (c *Client) StartRestoreFetch(ctx context.Context, dest, name string) (string, error) {
	var v struct {
		Job string `json:"job"`
	}
	return v.Job, c.call(ctx, "POST", "/v1/server-restore/fetch", map[string]string{"dest": dest, "name": name}, &v)
}

// StartRestoreCheck checks the waiting file with its passphrase.
func (c *Client) StartRestoreCheck(ctx context.Context, pass string) (string, error) {
	var v struct {
		Job string `json:"job"`
	}
	return v.Job, c.call(ctx, "POST", "/v1/server-restore/check", map[string]string{"passphrase": pass}, &v)
}

// StartServerRestore restores the checked file.
func (c *Client) StartServerRestore(ctx context.Context, panelVersion string) (string, error) {
	var v struct {
		Job string `json:"job"`
	}
	return v.Job, c.call(ctx, "POST", "/v1/server-restore/start", map[string]string{"panel_version": panelVersion}, &v)
}

// RestoreNoted marks the last restore as written into the audit log.
func (c *Client) RestoreNoted(ctx context.Context) error {
	return c.call(ctx, "POST", "/v1/server-restore/noted", nil, nil)
}
