package sites

// Country of a visit (DASH-02 wave 2, decision GEO-1 = A). The agent keeps the free "IP to Country Lite" database of
// DB-IP (CC BY 4.0, https://db-ip.com, attribution shown next to every country chart) at <data>/geo/country.mmdb
// and looks up the country of each new visitor on the server itself: no address leaves the server. The database
// is published monthly; the agent checks once an hour whether this month's file is there and fetches it when not
// (at most one try every 6 hours). A new file is used only after it opens as a country database; the previous one
// is kept as country.mmdb.prev. No file = countries unknown, never guessed.

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

const (
	geoMaxBytes = 128 << 20 // the unpacked database (about 8 MB in 2026)
	geoRetry    = 6 * time.Hour
	// GeoSource is the address of the monthly file; %s is the month (2006-01).
	GeoSource = "https://download.db-ip.com/free/dbip-country-lite-%s.mmdb.gz"
)

type geoState struct {
	mu    sync.Mutex
	db    *maxminddb.Reader
	mod   time.Time // modification time of the open file
	busy  atomic.Bool
	month string // month of the file in use (2006-01), from its build time
}

// GeoStatus is what the pages show about the country database.
type GeoStatus struct {
	On    bool   `json:"on"`    // a database is in use
	Month string `json:"month"` // its month
}

type geoMeta struct {
	LastTry int64  `json:"last_try"`
	Month   string `json:"month"`
	Error   string `json:"error,omitempty"`
}

func (m *Manager) geoDir() string  { return filepath.Join(m.cfg.Data, "geo") }
func (m *Manager) geoFile() string { return filepath.Join(m.geoDir(), "country.mmdb") }

func (m *Manager) geoSt() *geoState {
	m.geoOnce.Do(func() { m.geo = &geoState{} })
	return m.geo
}

// geoReader opens the database, again when the file changed; nil when there is none.
func (m *Manager) geoReader() *maxminddb.Reader {
	g := m.geoSt()
	g.mu.Lock()
	defer g.mu.Unlock()
	fi, err := os.Stat(m.geoFile())
	if err != nil {
		if g.db != nil {
			_ = g.db.Close()
			g.db, g.month = nil, ""
		}
		return nil
	}
	if g.db != nil && fi.ModTime().Equal(g.mod) {
		return g.db
	}
	db, err := openCountryDB(m.geoFile())
	if err != nil {
		return g.db // keep the one that worked
	}
	if g.db != nil {
		_ = g.db.Close()
	}
	g.db, g.mod = db, fi.ModTime()
	g.month = time.Unix(int64(db.Metadata.BuildEpoch), 0).UTC().Format("2006-01")
	return g.db
}

// openCountryDB opens a file and accepts it only as a country database.
func openCountryDB(path string) (*maxminddb.Reader, error) {
	db, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(strings.ToLower(db.Metadata.DatabaseType), "country") {
		_ = db.Close()
		return nil, fmt.Errorf("not a country database: %q", db.Metadata.DatabaseType)
	}
	return db, nil
}

// country returns the ISO code of an address ("" when unknown: no database, private address, not listed).
func (m *Manager) country(ip string) string {
	db := m.geoReader()
	if db == nil {
		return ""
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return ""
	}
	var rec struct {
		Country struct {
			ISOCode string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if err := db.Lookup(a.Unmap()).Decode(&rec); err != nil {
		return ""
	}
	c := strings.ToUpper(rec.Country.ISOCode)
	if len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
		return ""
	}
	return c
}

// Geo says whether a country database is in use.
func (m *Manager) Geo() GeoStatus {
	if m.geoReader() == nil {
		return GeoStatus{}
	}
	g := m.geoSt()
	g.mu.Lock()
	defer g.mu.Unlock()
	return GeoStatus{On: true, Month: g.month}
}

func (m *Manager) geoMeta() geoMeta {
	var g geoMeta
	if b, err := os.ReadFile(filepath.Join(m.geoDir(), "state.json")); err == nil {
		_ = json.Unmarshal(b, &g)
	}
	return g
}

// GeoTick fetches this month's database when it is not there yet (once an hour from the watch loop; one try
// every 6 hours at most). It runs in the background and never blocks the watchdog.
func (m *Manager) GeoTick(ctx context.Context, now time.Time) {
	g := m.geoSt()
	month := now.UTC().Format("2006-01")
	if m.geoReader() != nil {
		g.mu.Lock()
		have := g.month
		g.mu.Unlock()
		if have == month {
			return
		}
	}
	meta := m.geoMeta()
	if now.Sub(time.Unix(meta.LastTry, 0)) < geoRetry {
		return
	}
	if !g.busy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer g.busy.Store(false)
		_ = m.fetchGeo(ctx, now)
	}()
}

// fetchGeo downloads the month's file (or the previous month's, early in a month before it is published).
func (m *Manager) fetchGeo(ctx context.Context, now time.Time) error {
	meta := geoMeta{LastTry: now.Unix()}
	var err error
	for _, mo := range []string{now.UTC().Format("2006-01"), now.UTC().AddDate(0, -1, 0).Format("2006-01")} {
		if err = m.fetchGeoMonth(ctx, mo); err == nil {
			meta.Month = mo
			break
		}
	}
	if err != nil {
		meta.Error = err.Error()
	}
	if b, e := json.Marshal(meta); e == nil {
		_ = os.MkdirAll(m.geoDir(), 0o700)
		_ = writeFile(filepath.Join(m.geoDir(), "state.json"), b, 0o600)
	}
	return err
}

var errGeoMissing = errors.New("not published")

func (m *Manager) fetchGeoMonth(ctx context.Context, month string) error {
	src := m.geoURL
	if src == "" {
		src = GeoSource
	}
	url := fmt.Sprintf(src, month)
	hc := m.geoHTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "nostek-agent")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return errGeoMissing
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s answered %d", url, resp.StatusCode)
	}
	zr, err := gzip.NewReader(io.LimitReader(resp.Body, geoMaxBytes))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.geoDir(), 0o700); err != nil {
		return err
	}
	tmp := m.geoFile() + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(zr, geoMaxBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > geoMaxBytes {
		err = errors.New("the country database is larger than expected")
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	db, err := openCountryDB(tmp)
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = db.Close()
	if _, err := os.Stat(m.geoFile()); err == nil {
		_ = os.Rename(m.geoFile(), m.geoFile()+".prev") // moved aside, never deleted
	}
	return os.Rename(tmp, m.geoFile())
}
