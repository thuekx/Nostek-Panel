package sites

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func groupEnv(t *testing.T) (*Manager, *fakeRunner, *fakeHost, string) {
	t.Helper()
	m, f, id := readySite(t)
	h := &fakeHost{}
	m.UseFirewall(h)
	m.srvEtc = t.TempDir()
	m.cgroupFS = t.TempDir()
	m.cpuFn = func() int { return 2 }
	m.memFn = func() int { return 4096 }
	return m, f, h, id
}

func hostCalls(h *fakeHost) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.calls, "\n")
}

// serviceCount counts the services of a rendered compose file.
func serviceCount(cf string) int {
	seen := map[string]bool{}
	eachService(cf, func(_ int, svc, _ string) { seen[svc] = true })
	return len(seen)
}

func TestGroupLifecycle(t *testing.T) {
	m, f, h, id := groupEnv(t)
	ctx := context.Background()
	l := GroupLimits{CPU: 150, Memory: 1024, Tasks: 512}
	if err := m.SetGroup(ctx, "a12", l); err != nil {
		t.Fatal(err)
	}
	unit := mustRead(t, filepath.Join(m.srvEtc, "systemd", "system", "npgroup-a12.slice"))
	for _, want := range []string{"[Slice]", "CPUQuota=150%", "MemoryMax=1024M", "MemorySwapMax=0", "TasksMax=512"} {
		if !strings.Contains(unit, want) {
			t.Errorf("slice unit lacks %q:\n%s", want, unit)
		}
	}
	c := hostCalls(h)
	if !strings.Contains(c, "systemctl daemon-reload") || !strings.Contains(c, "systemctl set-property --runtime npgroup-a12.slice CPUQuota=150% MemoryMax=1024M MemorySwapMax=0 TasksMax=512") ||
		!strings.Contains(c, "systemctl start npgroup-a12.slice") {
		t.Errorf("limits not applied to the running slice:\n%s", c)
	}

	// into the group: every service of the website runs in its slice
	if err := m.SetSiteGroup(ctx, id, "a12"); err != nil {
		t.Fatal(err)
	}
	cf := mustRead(t, filepath.Join(m.dir(id), "compose.yml"))
	if n, want := strings.Count(cf, "cgroup_parent: npgroup-a12.slice"), serviceCount(cf); n != want || n == 0 {
		t.Errorf("%d of %d services in the group:\n%s", n, want, cf)
	}
	if !strings.Contains(calls(f), "up -d --wait") {
		t.Errorf("containers not recreated in the group: %s", calls(f))
	}
	if s, _ := m.Get(id); s.Group != "a12" {
		t.Errorf("site.json group %q", s.Group)
	}

	// memory in use, read from the slice's cgroup
	dir := filepath.Join(m.cgroupFS, "npgroup.slice", "npgroup-a12.slice")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "memory.current"), []byte("314572800\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if g, _ := m.Groups(); len(g) != 1 || g[0].CPUUsec != -1 {
		t.Fatalf("cpu without cpu.stat: %+v", g)
	}
	stat := "usage_usec 7250000\nuser_usec 5000000\nsystem_usec 2250000\nnr_periods 0\n"
	if err := os.WriteFile(filepath.Join(dir, "cpu.stat"), []byte(stat), 0o644); err != nil {
		t.Fatal(err)
	}
	g, err := m.Groups()
	if err != nil || len(g) != 1 || g[0].Name != "a12" || g[0].GroupLimits != l || len(g[0].Sites) != 1 || g[0].Sites[0] != id || g[0].MemUsed != 300 ||
		g[0].CPUUsec != 7250000 {
		t.Fatalf("groups %+v %v", g, err)
	}

	// a group with a website cannot go; out of the group, it can
	if err := m.DeleteGroup(ctx, "a12"); !errors.Is(err, ErrBadInput) {
		t.Fatalf("delete with a website: %v", err)
	}
	if err := m.SetSiteGroup(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if cf := mustRead(t, filepath.Join(m.dir(id), "compose.yml")); strings.Contains(cf, "cgroup_parent") {
		t.Errorf("still in the group:\n%s", cf)
	}
	if err := m.DeleteGroup(ctx, "a12"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.srvEtc, "systemd", "system", "npgroup-a12.slice")); !os.IsNotExist(err) {
		t.Error("slice unit left behind")
	}
	if g, _ := m.Groups(); len(g) != 0 {
		t.Errorf("groups after delete %+v", g)
	}
}

func TestGroupRefused(t *testing.T) {
	m, _, _, id := groupEnv(t)
	ctx := context.Background()
	ok := GroupLimits{CPU: 100, Memory: 512, Tasks: 256}
	for name, l := range map[string]GroupLimits{
		"Bad-Name":              ok,
		"":                      ok,
		strings.Repeat("a", 25): ok,
		"lowcpu":                {CPU: 5, Memory: 512, Tasks: 256},
		"bigcpu":                {CPU: 201, Memory: 512, Tasks: 256}, // 2 cores
		"lowmem":                {CPU: 100, Memory: 64, Tasks: 256},
		"bigmem":                {CPU: 100, Memory: 4097, Tasks: 256},
		"lowtasks":              {CPU: 100, Memory: 512, Tasks: 10},
	} {
		if err := m.SetGroup(ctx, name, l); !errors.Is(err, ErrBadInput) {
			t.Errorf("%q %+v: %v", name, l, err)
		}
	}
	if err := m.SetSiteGroup(ctx, id, "none"); !errors.Is(err, ErrBadInput) {
		t.Errorf("unknown group: %v", err)
	}
	if err := m.DeleteGroup(ctx, "none"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete unknown: %v", err)
	}
}

func TestGroupPutBackOnFailure(t *testing.T) {
	m, _, h, _ := groupEnv(t)
	ctx := context.Background()
	if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 100, Memory: 512, Tasks: 256}); err != nil {
		t.Fatal(err)
	}
	h.fail = "set-property"
	if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 200, Memory: 1024, Tasks: 512}); err == nil {
		t.Fatal("failure not reported")
	}
	if unit := mustRead(t, filepath.Join(m.srvEtc, "systemd", "system", "npgroup-a1.slice")); !strings.Contains(unit, "MemoryMax=512M") {
		t.Errorf("previous limits not put back:\n%s", unit)
	}
	if g, _ := m.Groups(); len(g) != 1 || g[0].Memory != 512 {
		t.Errorf("groups.json changed: %+v", g)
	}
	if err := m.SetGroup(ctx, "a2", GroupLimits{CPU: 100, Memory: 512, Tasks: 256}); err == nil {
		t.Fatal("failure not reported")
	}
	if _, err := os.Stat(filepath.Join(m.srvEtc, "systemd", "system", "npgroup-a2.slice")); !os.IsNotExist(err) {
		t.Error("new slice unit left after a failure")
	}
}

func TestGroupNative(t *testing.T) {
	s := Site{ID: "n-example-test", PHP: "8.4", Group: "a7"}
	p := NativePaths{Etc: "/etc", Run: "/run", Data: "/srv/nostek"}
	if unit := s.NativeService(p); !strings.Contains(unit, "\nSlice=npgroup-a7.slice\n") {
		t.Errorf("native service not in the group:\n%s", unit)
	}
	if !strings.Contains(strings.Join(s.nativeSandbox(p), " "), "Slice=npgroup-a7.slice") {
		t.Error("WP-CLI runs not in the group")
	}
	s.Group = ""
	if strings.Contains(s.NativeService(p), "Slice=") {
		t.Error("slice without a group")
	}
}

const quotaOnOut = "project quota on / (/dev/vda2) is on\n"

func TestGroupDiskWithoutQuota(t *testing.T) {
	m, _, h, id := groupEnv(t)
	ctx := context.Background()
	if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Disk: 1024}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("disk limit without project quota: %v", err)
	}
	if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 100, Memory: 512, Tasks: 256}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetSiteGroup(ctx, id, "a1"); err != nil {
		t.Fatal(err)
	}
	if c := hostCalls(h); strings.Contains(c, "chattr") || strings.Contains(c, "setquota") {
		t.Errorf("quota tools used while quota is off:\n%s", c)
	}
	if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Inodes: 5000}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("file limit without project quota: %v", err)
	}
	if g, _ := m.Groups(); len(g) != 1 || g[0].DiskUsed != -1 || g[0].InodesUsed != -1 {
		t.Errorf("disk use without quota: %+v", g)
	}
}

func TestGroupDisk(t *testing.T) {
	m, _, h, id := groupEnv(t)
	h.out = map[string]string{"quotaon": quotaOnOut}
	ctx := context.Background()
	for _, d := range []int{-1, 100, GroupMaxDisk + 1} {
		if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Disk: d}); !errors.Is(err, ErrBadInput) {
			t.Errorf("disk %d: %v", d, err)
		}
	}
	if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Disk: 1024}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetGroup(ctx, "b2", GroupLimits{CPU: 100, Memory: 512, Tasks: 256}); err != nil {
		t.Fatal(err)
	}
	c := hostCalls(h)
	if !strings.Contains(c, "setquota -P 4200001 0 1048576 0 0 /") || !strings.Contains(c, "setquota -P 4200002 0 0 0 0 /") {
		t.Errorf("group limits not set:\n%s", c)
	}

	// into the group: every file of the website in the group's project, new files inherit it
	if err := m.SetSiteGroup(ctx, id, "a1"); err != nil {
		t.Fatal(err)
	}
	if want := "chattr -R +P -p 4200001 " + m.dir(id); !strings.Contains(hostCalls(h), want) {
		t.Errorf("website files not in the project, want %q:\n%s", want, hostCalls(h))
	}

	// disk in use, from the project quota
	h.mu.Lock()
	h.out["repquota"] = "*** Report for project quotas on device /dev/vda2\nBlock grace time: 7days; Inode grace time: 7days\n" +
		"                        Block limits                File limits\nProject         used    soft    hard  grace    used  soft  hard  grace\n" +
		"----------------------------------------------------------------------\n#0        --  8000000       0       0         470000     0     0\n" +
		"#4200001  --  314572       0 1048576           3021     0     0\n"
	h.mu.Unlock()
	g, err := m.Groups()
	if err != nil || len(g) != 2 || g[0].Name != "a1" || g[0].DiskUsed != 307 || g[0].InodesUsed != 3021 || g[0].Disk != 1024 || g[1].DiskUsed != 0 || g[1].InodesUsed != 0 {
		t.Fatalf("groups %+v %v", g, err)
	}

	// a change of limits puts the files of its websites into the project again
	h.mu.Lock()
	h.calls = nil
	h.mu.Unlock()
	if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Disk: 2048}); err != nil {
		t.Fatal(err)
	}
	if c := hostCalls(h); !strings.Contains(c, "chattr -R +P -p 4200001 "+m.dir(id)) || !strings.Contains(c, "setquota -P 4200001 0 2097152 0 0 /") {
		t.Errorf("change not applied:\n%s", c)
	}

	// out of the group: back to no project; the group goes, its limit is cleared and its id is free again
	if err := m.SetSiteGroup(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hostCalls(h), "chattr -R -P -p 0 "+m.dir(id)) {
		t.Errorf("website files still in the project:\n%s", hostCalls(h))
	}
	if err := m.DeleteGroup(ctx, "a1"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hostCalls(h), "setquota -P 4200001 0 0 0 0 /") {
		t.Errorf("limit of a deleted group not cleared:\n%s", hostCalls(h))
	}
	if err := m.SetGroup(ctx, "c3", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Disk: 512}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hostCalls(h), "setquota -P 4200001 0 524288 0 0 /") {
		t.Errorf("free id not given again:\n%s", hostCalls(h))
	}

	// GRP-04: a limit on files and folders, alone or with a disk limit
	for _, n := range []int{-1, 999, GroupMaxInodes + 1} {
		if err := m.SetGroup(ctx, "c3", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Inodes: n}); !errors.Is(err, ErrBadInput) {
			t.Errorf("inodes %d: %v", n, err)
		}
	}
	if err := m.SetGroup(ctx, "c3", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Disk: 512, Inodes: 100000}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hostCalls(h), "setquota -P 4200001 0 524288 0 100000 /") {
		t.Errorf("file limit not set:\n%s", hostCalls(h))
	}
}

func TestGroupDiskFailure(t *testing.T) {
	m, _, h, id := groupEnv(t)
	h.out = map[string]string{"quotaon": quotaOnOut}
	ctx := context.Background()
	if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Disk: 1024}); err != nil {
		t.Fatal(err)
	}
	h.fail = "chattr -R +P"
	if err := m.SetSiteGroup(ctx, id, "a1"); err == nil {
		t.Fatal("failure not reported")
	}
	if s, _ := m.Get(id); s.Group != "" {
		t.Errorf("website moved although its files are not in the project: %q", s.Group)
	}
	if cf := mustRead(t, filepath.Join(m.dir(id), "compose.yml")); strings.Contains(cf, "cgroup_parent") {
		t.Error("compose file changed")
	}
	h.fail = "setquota -P 4200001 0 2097152"
	if err := m.SetGroup(ctx, "a1", GroupLimits{CPU: 100, Memory: 512, Tasks: 256, Disk: 2048}); err == nil {
		t.Fatal("failure not reported")
	}
	if g, _ := m.Groups(); len(g) != 1 || g[0].Disk != 1024 {
		t.Errorf("groups.json changed: %+v", g)
	}
	if unit := mustRead(t, filepath.Join(m.srvEtc, "systemd", "system", "npgroup-a1.slice")); !strings.Contains(unit, "MemoryMax=512M") {
		t.Errorf("slice unit not put back:\n%s", unit)
	}
}

func TestOnlySpecialFiles(t *testing.T) {
	for out, want := range map[string]bool{
		"chattr: Operation not supported while setting project on /srv/x/redis.sock\n":                                             true,
		"chattr: Operation not supported while setting flags on /a\nchattr: No space left on device while setting project on /b\n": false,
		"": false,
	} {
		if got := onlySpecialFiles([]byte(out)); got != want {
			t.Errorf("%q: %v", out, got)
		}
	}
}

func TestParseRepquota(t *testing.T) {
	r := parseRepquota("#4200001  +-  2000  0 1024  6days  10 0 0\n#x -- 1\nProject used\n#4200002 -- 0 0 0 0 0 0\n#4200003 -+ 5 0 0 1001 0 1000 none\n")
	if len(r) != 3 || r[4200001] != (repUse{2000, 10}) || r[4200002] != (repUse{}) || r[4200003] != (repUse{5, 1001}) {
		t.Errorf("%v", r)
	}
}

// GRP-04: disk speed limits on the slice, cleared again at 0, and bytes read and written from io.stat.
func TestGroupIO(t *testing.T) {
	m, _, h, _ := groupEnv(t)
	ctx := context.Background()
	l := GroupLimits{CPU: 100, Memory: 512, Tasks: 256, IOMBps: 20, IOPS: 400}
	if err := m.SetGroup(ctx, "io1", l); err != nil {
		t.Fatal(err)
	}
	unit := mustRead(t, filepath.Join(m.srvEtc, "systemd", "system", "npgroup-io1.slice"))
	for _, want := range []string{"IOReadBandwidthMax=/ 20M", "IOWriteBandwidthMax=/ 20M", "IOReadIOPSMax=/ 400", "IOWriteIOPSMax=/ 400"} {
		if !strings.Contains(unit, want) {
			t.Errorf("slice unit lacks %q:\n%s", want, unit)
		}
	}
	if c := hostCalls(h); !strings.Contains(c, "TasksMax=256 IOReadBandwidthMax=/ 20M IOWriteBandwidthMax=/ 20M IOReadIOPSMax=/ 400 IOWriteIOPSMax=/ 400") {
		t.Errorf("disk speed not applied to the running slice:\n%s", c)
	}
	// back to no limit: the unit has none, the running slice gets empty values that remove them
	h.mu.Lock()
	h.calls = nil
	h.mu.Unlock()
	l.IOMBps, l.IOPS = 0, 0
	if err := m.SetGroup(ctx, "io1", l); err != nil {
		t.Fatal(err)
	}
	if unit := mustRead(t, filepath.Join(m.srvEtc, "systemd", "system", "npgroup-io1.slice")); strings.Contains(unit, "IO") {
		t.Errorf("unit keeps a disk speed limit:\n%s", unit)
	}
	if c := hostCalls(h); !strings.Contains(c, "TasksMax=256 IOReadBandwidthMax= IOWriteBandwidthMax= IOReadIOPSMax= IOWriteIOPSMax=") {
		t.Errorf("disk speed limits not removed from the running slice:\n%s", c)
	}
	// limits outside the bounds
	for _, bad := range []GroupLimits{{CPU: 100, Memory: 512, Tasks: 256, IOMBps: -1}, {CPU: 100, Memory: 512, Tasks: 256, IOPS: 10},
		{CPU: 100, Memory: 512, Tasks: 256, IOMBps: GroupMaxIOMBps + 1}} {
		if err := m.SetGroup(ctx, "io2", bad); !errors.Is(err, ErrBadInput) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	// bytes read and written: -1 without io.stat, the sum over disks with it
	if g, _ := m.Groups(); len(g) != 1 || g[0].IORead != -1 || g[0].IOWrite != -1 {
		t.Fatalf("io without io.stat: %+v", g)
	}
	dir := filepath.Join(m.cgroupFS, "npgroup.slice", "npgroup-io1.slice")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stat := "253:0 rbytes=1048576 wbytes=2097152 rios=10 wios=20 dbytes=0 dios=0\n7:1 rbytes=1024 wbytes=0 rios=1 wios=0 dbytes=0 dios=0\n"
	if err := os.WriteFile(filepath.Join(dir, "io.stat"), []byte(stat), 0o644); err != nil {
		t.Fatal(err)
	}
	if g, _ := m.Groups(); g[0].IORead != 1049600 || g[0].IOWrite != 2097152 {
		t.Fatalf("io.stat: %+v", g[0])
	}

	// GRP-05: limit counters, -1 where a file or a key is missing
	if g, _ := m.Groups(); g[0].LimitHits != (LimitHits{-1, -1, -1, -1, -1}) {
		t.Fatalf("hits without files: %+v", g[0].LimitHits)
	}
	for f, c := range map[string]string{
		"memory.events": "low 0\nhigh 0\nmax 12\noom 1\noom_kill 1\noom_group_kill 0\n",
		"cpu.stat":      "usage_usec 9000\nuser_usec 6000\nsystem_usec 3000\nnr_periods 100\nnr_throttled 7\nthrottled_usec 350000\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if g, _ := m.Groups(); g[0].LimitHits != (LimitHits{MemoryMax: 12, OOMKills: 1, CPUThrottled: 7, CPUThrottledUsec: 350000, TasksMax: -1}) || g[0].CPUUsec != 9000 {
		t.Fatalf("hits: %+v", g[0])
	}
}
