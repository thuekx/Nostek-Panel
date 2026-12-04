package sites

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// mmdb builds a small IPv4 country database in the MaxMind DB format used by DB-IP's "IP to Country Lite"
// (metadata and record layout as in dbip-country-lite-2026-12.mmdb: database_type "DBIP-Country-Lite", record
// size 24, country.iso_code), mapping each /8 network to a country.
func mmdb(t *testing.T, dbType string, nets map[byte]string) []byte {
	t.Helper()
	str := func(s string) []byte { return append([]byte{byte(2<<5 | len(s))}, s...) }
	mp := func(n int) []byte { return []byte{byte(7<<5 | n)} }
	uint16v := func(v uint16) []byte { return []byte{5<<5 | 2, byte(v >> 8), byte(v)} }
	uint32v := func(v uint32) []byte {
		b := []byte{6<<5 | 4, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(b[1:], v)
		return b
	}
	// data section: one record per country
	var data []byte
	off := map[string]int{}
	for _, cc := range nets {
		if _, ok := off[cc]; ok {
			continue
		}
		off[cc] = len(data)
		data = append(data, mp(1)...)
		data = append(data, str("country")...)
		data = append(data, mp(1)...)
		data = append(data, str("iso_code")...)
		data = append(data, str(cc)...)
	}
	// search tree: 8 levels for the first octet, a full binary tree of 255 nodes
	const nodes = 255
	rec := func(v uint32) []byte { return []byte{byte(v >> 16), byte(v >> 8), byte(v)} }
	var tree []byte
	for n := 0; n < nodes; n++ {
		for bit := 0; bit < 2; bit++ {
			child := 2*n + 1 + bit
			if child < nodes {
				tree = append(tree, rec(uint32(child))...)
				continue
			}
			octet := byte(child - nodes)
			if cc, ok := nets[octet]; ok {
				tree = append(tree, rec(uint32(nodes+16+off[cc]))...)
			} else {
				tree = append(tree, rec(nodes)...) // empty
			}
		}
	}
	var b bytes.Buffer
	b.Write(tree)
	b.Write(make([]byte, 16))
	b.Write(data)
	b.WriteString("\xab\xcd\xefMaxMind.com")
	b.Write(mp(9))
	b.Write(str("node_count"))
	b.Write(uint32v(nodes))
	b.Write(str("record_size"))
	b.Write(uint16v(24))
	b.Write(str("ip_version"))
	b.Write(uint16v(4))
	b.Write(str("database_type"))
	b.Write(str(dbType))
	b.Write(str("languages"))
	b.Write([]byte{1, 4}) // array (extended type 11) of 1
	b.Write(str("en"))
	b.Write(str("binary_format_major_version"))
	b.Write(uint16v(2))
	b.Write(str("binary_format_minor_version"))
	b.Write(uint16v(0))
	b.Write(str("build_epoch"))
	b.Write([]byte{4, 2}) // uint64 (extended type 9), 4 bytes
	be := make([]byte, 4)
	binary.BigEndian.PutUint32(be, uint32(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix()))
	b.Write(be)
	b.Write(str("description"))
	b.Write(mp(0))
	return b.Bytes()
}

func gzipBytes(b []byte) []byte {
	var o bytes.Buffer
	w := gzip.NewWriter(&o)
	_, _ = w.Write(b)
	_ = w.Close()
	return o.Bytes()
}

func TestGeoFetchAndLookup(t *testing.T) {
	m, _, _ := readySite(t)
	good := gzipBytes(mmdb(t, "DBIP-Country-Lite", map[byte]string{203: "ID", 198: "SG"}))
	var hits atomic.Int32
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/dbip-country-lite-2026-11.mmdb.gz":
			_, _ = w.Write(good)
		case "/bad-2026-12.mmdb.gz":
			_, _ = w.Write(gzipBytes(mmdb(t, "GeoLite2-City", map[byte]string{203: "ID"})))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	m.geoURL, m.geoHTTP = srv.URL+"/dbip-country-lite-%s.mmdb.gz", srv.Client()
	if m.country("203.0.113.9") != "" || m.Geo().On {
		t.Fatal("no database must mean unknown")
	}
	now := time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC) // December's file not published yet: November's is used
	if err := m.fetchGeo(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, " ") != "/dbip-country-lite-2026-12.mmdb.gz /dbip-country-lite-2026-11.mmdb.gz" {
		t.Errorf("asked %v", asked)
	}
	for ip, want := range map[string]string{"203.0.113.9": "ID", "198.51.100.7": "SG", "::ffff:203.0.113.9": "ID", "8.8.8.8": "", "10.0.0.1": "", "nonsense": ""} {
		if got := m.country(ip); got != want {
			t.Errorf("country(%s) = %q, want %q", ip, got, want)
		}
	}
	if st := m.Geo(); !st.On || st.Month != "2026-12" {
		t.Errorf("status %+v", st)
	}
	if fi, err := os.Stat(m.geoFile()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("database file %v", err)
	}
	// a file that is not a country database is refused and the one in use stays
	m.geoURL = srv.URL + "/bad-%s.mmdb.gz"
	if err := m.fetchGeoMonth(context.Background(), "2026-12"); err == nil {
		t.Error("a city database was accepted")
	}
	if _, err := os.Stat(m.geoFile() + ".new"); !os.IsNotExist(err) {
		t.Error("refused file left behind")
	}
	if m.country("203.0.113.9") != "ID" {
		t.Error("the database in use was lost")
	}
	// GeoTick: not again within 6 hours of a try
	n := hits.Load()
	m.GeoTick(context.Background(), now.Add(time.Hour))
	time.Sleep(50 * time.Millisecond)
	if hits.Load() != n {
		t.Error("tried again within 6 hours")
	}
	if b, err := os.ReadFile(filepath.Join(m.geoDir(), "state.json")); err != nil || !strings.Contains(string(b), `"month":"2026-11"`) {
		t.Errorf("state %s %v", b, err)
	}
}

func TestStatsCountries(t *testing.T) {
	s := &siteStats{}
	own := func(string) bool { return false }
	cc := func(ip string) string {
		if strings.HasPrefix(ip, "203.") {
			return "ID"
		}
		return ""
	}
	at := time.Now()
	for _, ip := range []string{"203.0.113.1", "203.0.113.1", "203.0.113.2", "198.51.100.1"} {
		s.add(statEntry{at: at, ip: ip, method: "GET", path: "/", status: 200, ua: "Mozilla", country: cc}, own)
	}
	s.add(statEntry{at: at, ip: "203.0.113.50", method: "GET", path: "/", status: 200, ua: "Googlebot", country: cc}, own)
	d := s.Days[len(s.Days)-1]
	if d.Countries["ID"] != 2 || d.Countries["-"] != 1 || len(d.Countries) != 2 {
		t.Errorf("countries %v (visitors once each, bots not counted)", d.Countries)
	}
}
