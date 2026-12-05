package sites

// GRP-01: website groups. A group is a systemd slice with limits for all its websites together: CPU, memory and
// the number of processes (GRP-04: and disk speed). A website in a group runs its containers (Docker: cgroup_parent) or its PHP-FPM service
// and WP-CLI runs (native: Slice=) inside that slice, so the websites of a group share its limits and cannot take
// more than the group has. A website's own limits (RES-01) stay as they are, inside the group's. Without groups
// nothing changes: every website runs as before.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// GroupLimits are the limits of one group, for all its websites together.
type GroupLimits struct {
	CPU    int `json:"cpu_percent"` // 100 = one CPU core
	Memory int `json:"memory_mb"`
	Tasks  int `json:"tasks"`             // processes and threads
	Disk   int `json:"disk_mb,omitempty"` // GRP-02: disk space of its websites (0 = no limit)
	// GRP-04: disk speed of its websites together, read and write each (0 = no limit)
	IOMBps int `json:"io_mbps,omitempty"` // MB per second
	IOPS   int `json:"iops,omitempty"`    // operations per second
	// GRP-04: number of files and folders of its websites together (0 = no limit; needs project quota like Disk)
	Inodes int `json:"inodes,omitempty"`
}

// Group is a group with its limits, its websites and what it uses now.
type Group struct {
	Name string `json:"name"`
	GroupLimits
	Sites    []string `json:"sites"`
	MemUsed  int      `json:"memory_used_mb"` // -1 when unknown
	DiskUsed int      `json:"disk_used_mb"`   // -1 when unknown (project quota off)
	// GRP-04: files and folders of its websites now (-1 when unknown: project quota off)
	InodesUsed int `json:"inodes_used"`
	// CPUUsec is the CPU time the group's websites used since its slice started, in microseconds (-1 when unknown).
	// Two readings a while apart give the CPU share in between.
	CPUUsec int64 `json:"cpu_usage_usec"`
	// GRP-04: bytes read and written by the group's websites since its slice started (-1 when unknown)
	IORead  int64 `json:"io_read_bytes"`
	IOWrite int64 `json:"io_write_bytes"`
	// GRP-05: how often its websites ran into a limit since its slice started (-1 when unknown). Two readings a while
	// apart give the hits in between; a smaller second reading means the slice started again.
	LimitHits
}

// LimitHits are the kernel's counters of a group's slice for its limits (GRP-05).
type LimitHits struct {
	MemoryMax        int64 `json:"memory_max_events"`  // memory.events max: memory reached its limit and had to be freed
	OOMKills         int64 `json:"oom_kills"`          // memory.events oom_kill: a process was stopped for lack of memory
	CPUThrottled     int64 `json:"cpu_throttled"`      // cpu.stat nr_throttled: periods in which CPU was held back
	CPUThrottledUsec int64 `json:"cpu_throttled_usec"` // cpu.stat throttled_usec: time CPU was held back
	TasksMax         int64 `json:"tasks_max_events"`   // pids.events max: a new process or thread was refused
}

var groupNameRe = regexp.MustCompile(`^[a-z0-9]{1,24}$`)

// Bounds of the limits: at least enough for one small website, at most the server.
const (
	GroupMinCPU    = 10
	GroupMinMemory = 128
	GroupMinTasks  = 64
	GroupMaxTasks  = 65536
	GroupMinIOMBps = 1 // GRP-04
	GroupMaxIOMBps = 100000
	GroupMinIOPS   = 50
	GroupMaxIOPS   = 10000000
	GroupMinInodes = 1000 // GRP-04
	GroupMaxInodes = 2000000000
)

// ioDevice is the path whose block device the disk speed limits apply to: the root file system, which holds the
// websites' files and databases (as the disk limit, GRP-02). systemd finds the whole disk behind it.
const ioDevice = "/"

// GroupSlice is the systemd slice of a group (systemd puts it inside npgroup.slice).
func GroupSlice(name string) string { return "npgroup-" + name + ".slice" }

func (m *Manager) groupsFile() string { return filepath.Join(m.cfg.Data, "groups.json") }

func (m *Manager) unitDir() string {
	if m.srvEtc != "" {
		return filepath.Join(m.srvEtc, "systemd", "system")
	}
	return "/etc/systemd/system"
}

func (m *Manager) cgroupRoot() string {
	if m.cgroupFS != "" {
		return m.cgroupFS
	}
	return "/sys/fs/cgroup"
}

func (m *Manager) cpus() int {
	if m.cpuFn != nil {
		return m.cpuFn()
	}
	return runtime.NumCPU()
}

func (m *Manager) readGroups() (map[string]GroupLimits, error) {
	g := map[string]GroupLimits{}
	b, err := os.ReadFile(m.groupsFile())
	if errors.Is(err, os.ErrNotExist) {
		return g, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &g); err != nil {
		return nil, fmt.Errorf("groups.json: %w", err)
	}
	return g, nil
}

func (m *Manager) writeGroups(g map[string]GroupLimits) error {
	b, _ := json.MarshalIndent(g, "", "  ")
	return writeFile(m.groupsFile(), append(b, '\n'), 0o644)
}

// checkGroup refuses a bad name or limits outside the bounds.
func (m *Manager) checkGroup(name string, l GroupLimits) error {
	if !groupNameRe.MatchString(name) {
		return fmt.Errorf("%w: a group name is 1-24 of a-z0-9", ErrBadInput)
	}
	if maxCPU := m.cpus() * 100; l.CPU < GroupMinCPU || l.CPU > maxCPU {
		return fmt.Errorf("%w: cpu_percent must be %d-%d (100 = one core, this server has %d)", ErrBadInput, GroupMinCPU, maxCPU, m.cpus())
	}
	if maxMem := m.memMB(); l.Memory < GroupMinMemory || (maxMem > 0 && l.Memory > maxMem) {
		return fmt.Errorf("%w: memory_mb must be %d-%d", ErrBadInput, GroupMinMemory, maxMem)
	}
	if l.Tasks < GroupMinTasks || l.Tasks > GroupMaxTasks {
		return fmt.Errorf("%w: tasks must be %d-%d", ErrBadInput, GroupMinTasks, GroupMaxTasks)
	}
	if l.Disk != 0 && (l.Disk < GroupMinDisk || l.Disk > GroupMaxDisk) {
		return fmt.Errorf("%w: disk_mb must be 0 (no limit) or %d-%d", ErrBadInput, GroupMinDisk, GroupMaxDisk)
	}
	if l.IOMBps != 0 && (l.IOMBps < GroupMinIOMBps || l.IOMBps > GroupMaxIOMBps) {
		return fmt.Errorf("%w: io_mbps must be 0 (no limit) or %d-%d", ErrBadInput, GroupMinIOMBps, GroupMaxIOMBps)
	}
	if l.IOPS != 0 && (l.IOPS < GroupMinIOPS || l.IOPS > GroupMaxIOPS) {
		return fmt.Errorf("%w: iops must be 0 (no limit) or %d-%d", ErrBadInput, GroupMinIOPS, GroupMaxIOPS)
	}
	if l.Inodes != 0 && (l.Inodes < GroupMinInodes || l.Inodes > GroupMaxInodes) {
		return fmt.Errorf("%w: inodes must be 0 (no limit) or %d-%d", ErrBadInput, GroupMinInodes, GroupMaxInodes)
	}
	return nil
}

// sliceProps are the systemd properties of a group's slice.
func sliceProps(l GroupLimits) []string {
	return append([]string{
		fmt.Sprintf("CPUQuota=%d%%", l.CPU),
		fmt.Sprintf("MemoryMax=%dM", l.Memory),
		"MemorySwapMax=0",
		fmt.Sprintf("TasksMax=%d", l.Tasks),
	}, ioProps(l)...)
}

// ioProps are the disk speed limits of a slice (GRP-04), read and write each; none when not limited.
func ioProps(l GroupLimits) []string {
	var p []string
	if l.IOMBps > 0 {
		p = append(p, fmt.Sprintf("IOReadBandwidthMax=%s %dM", ioDevice, l.IOMBps), fmt.Sprintf("IOWriteBandwidthMax=%s %dM", ioDevice, l.IOMBps))
	}
	if l.IOPS > 0 {
		p = append(p, fmt.Sprintf("IOReadIOPSMax=%s %d", ioDevice, l.IOPS), fmt.Sprintf("IOWriteIOPSMax=%s %d", ioDevice, l.IOPS))
	}
	return p
}

// runtimeProps are the properties set on a running slice: its limits, and an empty value for a disk speed limit it
// had before but no longer has (an empty value removes the earlier one).
func runtimeProps(prev, l GroupLimits) []string {
	p := sliceProps(l)
	if prev.IOMBps > 0 && l.IOMBps == 0 {
		p = append(p, "IOReadBandwidthMax=", "IOWriteBandwidthMax=")
	}
	if prev.IOPS > 0 && l.IOPS == 0 {
		p = append(p, "IOReadIOPSMax=", "IOWriteIOPSMax=")
	}
	return p
}

// SliceUnit renders the slice unit of a group.
func SliceUnit(name string, l GroupLimits) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Generated by nostek-agent for website group %s. Do not edit: the agent rewrites it.\n[Unit]\nDescription=Nostek website group %s\n\n[Slice]\n", name, name)
	for _, p := range sliceProps(l) {
		b.WriteString(p + "\n")
	}
	return b.String()
}

// Groups lists the groups with their websites and memory in use.
func (m *Manager) Groups() ([]Group, error) {
	g, err := m.readGroups()
	if err != nil {
		return nil, err
	}
	list, err := m.List()
	if err != nil {
		return nil, err
	}
	members := map[string][]string{}
	for _, s := range list {
		if s.Group != "" {
			members[s.Group] = append(members[s.Group], s.ID)
		}
	}
	disk, quota := m.diskUsed(context.Background()), m.quotaOn(context.Background())
	out := make([]Group, 0, len(g))
	for name, l := range g {
		sites := members[name]
		if sites == nil {
			sites = []string{}
		}
		sort.Strings(sites)
		du, files := -1, -1
		if quota {
			du, files = disk[name].mb, disk[name].files
		}
		rd, wr := m.groupIO(name)
		out = append(out, Group{Name: name, GroupLimits: l, Sites: sites, MemUsed: m.groupMem(name), DiskUsed: du, InodesUsed: files,
			CPUUsec: m.groupCPU(name), IORead: rd, IOWrite: wr, LimitHits: m.groupHits(name)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// groupCPU is the CPU time a group's slice used in microseconds, from usage_usec in its cpu.stat (-1 when unknown).
func (m *Manager) groupCPU(name string) int64 {
	b, err := os.ReadFile(filepath.Join(m.cgroupRoot(), "npgroup.slice", GroupSlice(name), "cpu.stat"))
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "usage_usec "); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n >= 0 {
				return n
			}
		}
	}
	return -1
}

// groupStat reads one "key value" line of a file of a group's slice (-1 when unknown).
func (m *Manager) groupStat(name, file, key string) int64 {
	b, err := os.ReadFile(filepath.Join(m.cgroupRoot(), "npgroup.slice", GroupSlice(name), file))
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, key+" "); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n >= 0 {
				return n
			}
		}
	}
	return -1
}

// groupHits are the limit counters of a group's slice (GRP-05).
func (m *Manager) groupHits(name string) LimitHits {
	return LimitHits{
		MemoryMax:        m.groupStat(name, "memory.events", "max"),
		OOMKills:         m.groupStat(name, "memory.events", "oom_kill"),
		CPUThrottled:     m.groupStat(name, "cpu.stat", "nr_throttled"),
		CPUThrottledUsec: m.groupStat(name, "cpu.stat", "throttled_usec"),
		TasksMax:         m.groupStat(name, "pids.events", "max"),
	}
}

// groupIO is what a group's slice read and wrote in bytes, summed over the disks in its io.stat (-1, -1 when
// unknown, e.g. nothing runs in it yet or the io controller is off).
func (m *Manager) groupIO(name string) (int64, int64) {
	b, err := os.ReadFile(filepath.Join(m.cgroupRoot(), "npgroup.slice", GroupSlice(name), "io.stat"))
	if err != nil {
		return -1, -1
	}
	var rd, wr int64
	for _, line := range strings.Split(string(b), "\n") {
		for _, f := range strings.Fields(line) {
			k, v, ok := strings.Cut(f, "=")
			n, err := strconv.ParseInt(v, 10, 64)
			if !ok || err != nil || n < 0 {
				continue
			}
			switch k {
			case "rbytes":
				rd += n
			case "wbytes":
				wr += n
			}
		}
	}
	return rd, wr
}

// groupMem is the memory a group's slice uses now in MB (-1 when unknown, e.g. nothing runs in it yet).
func (m *Manager) groupMem(name string) int {
	b, err := os.ReadFile(filepath.Join(m.cgroupRoot(), "npgroup.slice", GroupSlice(name), "memory.current"))
	if err != nil {
		return -1
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return -1
	}
	return int(n >> 20)
}

// SetGroup makes a group or changes its limits; the new limits apply at once to the websites running in it.
func (m *Manager) SetGroup(ctx context.Context, name string, l GroupLimits) error {
	if err := m.checkGroup(name, l); err != nil {
		return err
	}
	if m.fw == nil {
		return errors.New("this agent cannot run systemctl")
	}
	if (l.Disk > 0 || l.Inodes > 0) && !m.quotaOn(ctx) {
		return fmt.Errorf("%w: disk and file limits need project quota on this server (host step QUOTA-01)", ErrBadInput)
	}
	if !m.mu.TryLock() {
		return ErrBusy
	}
	defer m.mu.Unlock()
	g, err := m.readGroups()
	if err != nil {
		return err
	}
	unit := filepath.Join(m.unitDir(), GroupSlice(name))
	prev, hadPrev := g[name]
	if err := os.MkdirAll(m.unitDir(), 0o755); err != nil {
		return err
	}
	if err := writeFile(unit, []byte(SliceUnit(name, l)), 0o644); err != nil {
		return err
	}
	undo := func() {
		if hadPrev {
			_ = writeFile(unit, []byte(SliceUnit(name, prev)), 0o644)
		} else {
			_ = os.Remove(unit)
		}
		_, _ = m.fw.Host(ctx, nil, "systemctl", "daemon-reload")
	}
	if out, err := m.fw.Host(ctx, nil, "systemctl", "daemon-reload"); err != nil {
		undo()
		return fmt.Errorf("systemctl daemon-reload: %s", tail(out))
	}
	// a slice that already runs websites takes its new limits now (the unit file keeps them after a reboot)
	args := append([]string{"set-property", "--runtime", GroupSlice(name)}, runtimeProps(prev, l)...)
	if out, err := m.fw.Host(ctx, nil, "systemctl", args...); err != nil {
		undo()
		return fmt.Errorf("systemctl set-property: %s", tail(out))
	}
	if out, err := m.fw.Host(ctx, nil, "systemctl", "start", GroupSlice(name)); err != nil {
		undo()
		return fmt.Errorf("systemctl start: %s", tail(out))
	}
	// GRP-02: the disk limit, and the files of its websites in its project (again on every change: this also puts
	// back files a restore or a copy brought in without the project)
	members, err := m.members(name)
	if err == nil {
		err = m.groupDisk(ctx, name, l, members)
	}
	if err != nil {
		undo()
		if hadPrev {
			_, _ = m.fw.Host(ctx, nil, "systemctl", append([]string{"set-property", "--runtime", GroupSlice(name)}, runtimeProps(l, prev)...)...)
		}
		return err
	}
	g[name] = l
	return m.writeGroups(g)
}

// DeleteGroup removes a group that has no website.
func (m *Manager) DeleteGroup(ctx context.Context, name string) error {
	if !groupNameRe.MatchString(name) {
		return ErrNotFound
	}
	if !m.mu.TryLock() {
		return ErrBusy
	}
	defer m.mu.Unlock()
	g, err := m.readGroups()
	if err != nil {
		return err
	}
	if _, ok := g[name]; !ok {
		return ErrNotFound
	}
	if m.fw == nil {
		return errors.New("this agent cannot run systemctl")
	}
	list, err := m.List()
	if err != nil {
		return err
	}
	for _, s := range list {
		if s.Group == name {
			return fmt.Errorf("%w: website %s is still in group %s", ErrBadInput, s.ID, name)
		}
	}
	delete(g, name)
	if err := m.writeGroups(g); err != nil {
		return err
	}
	m.dropGroupDisk(ctx, name)
	if err := os.Remove(filepath.Join(m.unitDir(), GroupSlice(name))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, _ = m.fw.Host(ctx, nil, "systemctl", "daemon-reload")
	return nil
}

// SetSiteGroup moves a website into a group ("" = out of every group) and restarts it there.
func (m *Manager) SetSiteGroup(ctx context.Context, id, group string) error {
	s, err := m.readySite(id)
	if err != nil {
		return err
	}
	if group != "" {
		g, err := m.readGroups()
		if err != nil {
			return err
		}
		if _, ok := g[group]; !ok {
			return fmt.Errorf("%w: there is no group %q", ErrBadInput, group)
		}
	}
	if s.Group == group {
		return nil
	}
	if !m.mu.TryLock() {
		return ErrBusy
	}
	defer m.mu.Unlock()
	next := s
	next.Group = group
	// GRP-02: the files go into the new group's project first, and back if the website cannot be moved
	if err := m.siteDisk(ctx, id, group); err != nil {
		return err
	}
	if err := m.writeLimits(ctx, next); err != nil {
		_ = m.siteDisk(ctx, id, s.Group)
		return err
	}
	return nil
}

// members are the websites of a group.
func (m *Manager) members(name string) ([]string, error) {
	list, err := m.List()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range list {
		if s.Group != name {
			continue
		}
		out = append(out, s.ID)
	}
	return out, nil
}

var cgroupLine = regexp.MustCompile(`^    cgroup_parent: `)

// applyGroup puts every service of a rendered compose file into the website's group (as the service's first key).
func applyGroup(cf, group string) string {
	if group == "" {
		return cf
	}
	lines := strings.Split(cf, "\n")
	first, seen := map[int]bool{}, map[string]bool{}
	eachService(cf, func(i int, svc, _ string) {
		if !seen[svc] {
			seen[svc], first[i] = true, true
		}
	})
	out := make([]string, 0, len(lines)+len(seen))
	for i, l := range lines {
		if cgroupLine.MatchString(l) {
			continue
		}
		if first[i] {
			out = append(out, "    cgroup_parent: "+GroupSlice(group))
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}
