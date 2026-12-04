package sysinfo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMissingSourcesStayUnknown(t *testing.T) {
	d := t.TempDir()
	s := Reader{ProcDir: filepath.Join(d, "none"), BackupFile: filepath.Join(d, "none")}.Read(context.Background())
	for name, st := range map[string]Status{"mem": s.MemStatus, "load": s.LoadStatus, "docker": s.DockerStatus, "backup": s.BackupStatus} {
		if st != Unknown {
			t.Errorf("%s = %s, want unknown", name, st)
		}
	}
}

func TestMemAndBackupLevels(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "meminfo"), "MemTotal: 1024000 kB\nMemAvailable: 51200 kB\n")
	bf := filepath.Join(d, "last")
	r := Reader{ProcDir: d, BackupFile: bf}

	write(t, bf, fmt.Sprintf("result=PASS unix=%d\n", time.Now().Add(-2*time.Hour).Unix()))
	s := r.Read(context.Background())
	if s.MemStatus != Bad {
		t.Errorf("mem 95%% used = %s, want bad", s.MemStatus)
	}
	if s.BackupStatus != OK {
		t.Errorf("fresh backup = %s, want ok", s.BackupStatus)
	}
	write(t, bf, fmt.Sprintf("result=PASS unix=%d\n", time.Now().Add(-40*time.Hour).Unix()))
	if st := r.Read(context.Background()).BackupStatus; st != Warn {
		t.Errorf("stale backup = %s, want warn", st)
	}
	write(t, bf, fmt.Sprintf("result=FAIL unix=%d\n", time.Now().Unix()))
	if st := r.Read(context.Background()).BackupStatus; st != Bad {
		t.Errorf("failed backup = %s, want bad", st)
	}
	write(t, bf, "garbage\n")
	if st := r.Read(context.Background()).BackupStatus; st != Unknown {
		t.Errorf("unreadable backup = %s, want unknown", st)
	}
}

func TestDockerStatus(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ServerVersion":"28.0.0","Containers":3,"ContainersRunning":2}`)
	}))
	defer ok.Close()
	s := Reader{DockerURL: ok.URL}.Read(context.Background())
	if s.DockerStatus != OK || s.ContainersRunning != 2 {
		t.Errorf("docker = %s running=%d", s.DockerStatus, s.ContainersRunning)
	}
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer down.Close()
	if st := (Reader{DockerURL: down.URL}).Read(context.Background()).DockerStatus; st != Bad {
		t.Errorf("docker 503 = %s, want bad", st)
	}
}

// TestHostDetails reads files in the format of a real Ubuntu 24.04 KVM guest (/proc/cpuinfo, loadavg, meminfo of
// a cloud VM, captured read-only) and Docker's /info fields.
func TestHostDetails(t *testing.T) {
	d := t.TempDir()
	cpu := "processor\t: 0\nvendor_id\t: GenuineIntel\nmodel name\t: Intel(R) Xeon(R) Processor @ 2.30GHz\nflags\t\t: fpu vme de pse tsc msr hypervisor lahf_lm\n\nprocessor\t: 1\nmodel name\t: Intel(R) Xeon(R) Processor @ 2.30GHz\nflags\t\t: fpu hypervisor\n"
	write(t, filepath.Join(d, "cpuinfo"), cpu)
	write(t, filepath.Join(d, "loadavg"), "1.16 0.35 0.11 1/133 2434\n")
	write(t, filepath.Join(d, "meminfo"), "MemTotal: 4000000 kB\nMemFree: 1000000 kB\nMemAvailable: 3000000 kB\nBuffers: 56992 kB\nCached: 869804 kB\nSwapTotal: 2097148 kB\nSwapFree: 1048574 kB\nSReclaimable: 78096 kB\n")
	ds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ServerVersion":"29.9.3","Containers":9,"ContainersRunning":7,"ContainersPaused":0,"ContainersStopped":2,"Images":14,"OperatingSystem":"Ubuntu 24.04.3 LTS","KernelVersion":"6.8.0-88-generic","Architecture":"x86_64"}`)
	}))
	defer ds.Close()
	s := Reader{ProcDir: d, DockerURL: ds.URL}.Read(context.Background())
	if s.CPUModel != "Intel(R) Xeon(R) Processor @ 2.30GHz" || s.Virtual != "vm" || s.CPUs != 2 {
		t.Errorf("cpu = %q %q %d", s.CPUModel, s.Virtual, s.CPUs)
	}
	if s.Load5 != 0.35 || s.Load15 != 0.11 || s.ProcsRunning != 1 || s.Procs != 133 {
		t.Errorf("load = %v %v %d/%d", s.Load5, s.Load15, s.ProcsRunning, s.Procs)
	}
	if s.SwapTotalMB != 2047 || s.SwapUsed != 1023 || s.MemCacheMB != 981 {
		t.Errorf("swap %d/%d cache %d", s.SwapUsed, s.SwapTotalMB, s.MemCacheMB)
	}
	if s.OS != "Ubuntu 24.04.3 LTS" || s.Kernel != "6.8.0-88-generic" || s.Arch != "x86_64" || s.Images != 14 || s.ContainersStopped != 2 {
		t.Errorf("docker info = %+v", s)
	}
	if s.At.IsZero() {
		t.Error("no read time")
	}
	write(t, filepath.Join(d, "cpuinfo"), "processor\t: 0\nmodel name\t: AMD EPYC\nflags\t\t: fpu sse\n")
	if v := (Reader{ProcDir: d}).Read(context.Background()).Virtual; v != "metal" {
		t.Errorf("no hypervisor flag = %q", v)
	}
}
