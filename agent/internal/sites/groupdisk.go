package sites

// GRP-02: a disk limit per website group. Every group gets its own ext4 project id; the folders of its websites
// (everything under <data>/sites/<id>: files, database, uploads) carry that id with the "inherit" flag, so new files
// get it too, and the project quota of the id is the group's disk limit. Only programs without CAP_SYS_RESOURCE are
// held to it, which is every website (Docker does not grant it, native PHP-FPM pools run as their own user); the
// agent itself (root) can still write, so backups and restores never fail half way. Project quota must be on for /
// (QUOTA-01); without it a group keeps working without a disk limit and disk_mb > 0 is refused.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Bounds of a group's disk limit (0 = no disk limit).
const (
	GroupMinDisk   = 256
	GroupMaxDisk   = 64 << 20 // 64 TB in MB
	groupProjectLo = 4200001  // project ids of groups: 4200001, 4200002, … (QUOTA-01's test uses 4190001)
)

func (m *Manager) groupProjectsFile() string { return filepath.Join(m.cfg.Data, "group-projects.json") }

// readProjects returns the project id of every group that has one.
func (m *Manager) readProjects() (map[string]int, error) {
	p := map[string]int{}
	b, err := os.ReadFile(m.groupProjectsFile())
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("group-projects.json: %w", err)
	}
	return p, nil
}

func (m *Manager) writeProjects(p map[string]int) error {
	b, _ := json.MarshalIndent(p, "", "  ")
	return writeFile(m.groupProjectsFile(), append(b, '\n'), 0o644)
}

// projectOf returns the group's project id, giving it the next free one first. An id is never given again while
// its group exists; a deleted group's id is free again once its limit is cleared.
func (m *Manager) projectOf(name string) (int, error) {
	p, err := m.readProjects()
	if err != nil {
		return 0, err
	}
	if id, ok := p[name]; ok {
		return id, nil
	}
	used := map[int]bool{}
	for _, id := range p {
		used[id] = true
	}
	id := groupProjectLo
	for used[id] {
		id++
	}
	p[name] = id
	return id, m.writeProjects(p)
}

// quotaOn tells whether project quota is enforced on / (QUOTA-01).
func (m *Manager) quotaOn(ctx context.Context) bool {
	if m.fw == nil {
		return false
	}
	out, err := m.fw.Host(ctx, nil, "quotaon", "-Pp", "/")
	// quotaon -p exits 1 when quota is on (its exit code is the state), so only the text counts
	_ = err
	return strings.Contains(string(out), "project quota on / ") && strings.Contains(string(out), " is on")
}

// setDiskLimit sets the project quota of a group: disk space in MB and the number of files and folders (GRP-04);
// 0 = no limit.
func (m *Manager) setDiskLimit(ctx context.Context, project, mb, inodes int) error {
	kb := strconv.Itoa(mb * 1024)
	if out, err := m.fw.Host(ctx, nil, "setquota", "-P", strconv.Itoa(project), "0", kb, "0", strconv.Itoa(inodes), "/"); err != nil {
		return fmt.Errorf("setquota: %s", tail(out))
	}
	return nil
}

// tagSite puts every file of a website into a project (0 = out of every group). Symbolic links are skipped by
// chattr; the inherit flag makes new files and folders take the project too.
func (m *Manager) tagSite(ctx context.Context, id string, project int) error {
	dir := m.dir(id)
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	flag := "+P"
	if project == 0 {
		flag = "-P"
	}
	if out, err := m.fw.Host(ctx, nil, "chattr", "-R", flag, "-p", strconv.Itoa(project), dir); err != nil && !onlySpecialFiles(out) {
		return fmt.Errorf("chattr: %s", tail(out))
	}
	return nil
}

// onlySpecialFiles is true when chattr failed only on files that cannot carry a project (sockets, pipes, devices):
// they hold no data, so the website's disk use is still counted.
func onlySpecialFiles(out []byte) bool {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for _, l := range lines {
		if !strings.Contains(l, "Operation not supported") {
			return false
		}
	}
	return len(lines) > 0 && lines[0] != ""
}

// groupDisk applies a group's disk limit and puts the files of its websites into its project. It does nothing
// when project quota is off and the group has no disk limit.
func (m *Manager) groupDisk(ctx context.Context, name string, l GroupLimits, sites []string) error {
	if !m.quotaOn(ctx) {
		if l.Disk > 0 || l.Inodes > 0 {
			return fmt.Errorf("%w: disk and file limits need project quota on this server (host step QUOTA-01)", ErrBadInput)
		}
		return nil
	}
	project, err := m.projectOf(name)
	if err != nil {
		return err
	}
	for _, id := range sites {
		if err := m.tagSite(ctx, id, project); err != nil {
			return fmt.Errorf("website %s: %w", id, err)
		}
	}
	return m.setDiskLimit(ctx, project, l.Disk, l.Inodes)
}

// siteDisk moves a website's files into its new group's project (or out of every project).
func (m *Manager) siteDisk(ctx context.Context, id, group string) error {
	if !m.quotaOn(ctx) {
		return nil
	}
	project := 0
	if group != "" {
		var err error
		if project, err = m.projectOf(group); err != nil {
			return err
		}
	}
	return m.tagSite(ctx, id, project)
}

// dropGroupDisk clears a deleted group's limit and frees its project id.
func (m *Manager) dropGroupDisk(ctx context.Context, name string) {
	p, err := m.readProjects()
	if err != nil {
		return
	}
	id, ok := p[name]
	if !ok {
		return
	}
	if m.quotaOn(ctx) {
		if err := m.setDiskLimit(ctx, id, 0, 0); err != nil {
			return // keep the id: it is not free while a limit may still hold
		}
	}
	delete(p, name)
	_ = m.writeProjects(p)
}

// projectUse is what a project holds now: disk space in MB and files and folders.
type projectUse struct{ mb, files int }

// diskUsed is the disk space and the files each group's websites use now, from the project quota (empty when it is
// off).
func (m *Manager) diskUsed(ctx context.Context) map[string]projectUse {
	used := map[string]projectUse{}
	if !m.quotaOn(ctx) {
		return used
	}
	p, err := m.readProjects()
	if err != nil || len(p) == 0 {
		return used
	}
	out, err := m.fw.Host(ctx, nil, "repquota", "-P", "-n", "/")
	if err != nil {
		return used
	}
	byID := parseRepquota(string(out))
	names := make([]string, 0, len(p))
	for n := range p {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		u := byID[p[n]] // a project without files is not listed: 0
		used[n] = projectUse{mb: u.kb >> 10, files: u.files}
	}
	return used
}

// repUse is one project's line of repquota: used blocks (KB) and used files.
type repUse struct{ kb, files int }

// parseRepquota reads the used blocks (KB) and files of each project from `repquota -P -n` lines like
// "#4200001  --  123456  0  1048576  3021  0  0". A block grace column follows the block hard limit only when the
// first flag is "+" (over a block limit), so the files column is the 6th or the 7th.
func parseRepquota(out string) map[int]repUse {
	r := map[int]repUse{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || !strings.HasPrefix(f[0], "#") {
			continue
		}
		id, err1 := strconv.Atoi(strings.TrimPrefix(f[0], "#"))
		kb, err2 := strconv.Atoi(f[2])
		if err1 != nil || err2 != nil {
			continue
		}
		u := repUse{kb: kb}
		fi := 5
		if strings.HasPrefix(f[1], "+") {
			fi = 6
		}
		if len(f) > fi {
			u.files, _ = strconv.Atoi(f[fi])
		}
		r[id] = u
	}
	return r
}
