//go:build !js && !ios && !android

package sshtunnel

import "testing"

func BenchmarkPass11PlatformFromUname(b *testing.B) {
	inputs := []string{"Linux x86_64\n", "Darwin arm64\n", "Linux aarch64\n"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		p, err := PlatformFromUname(inputs[i%len(inputs)])
		if err != nil || p.OS == "" || p.Arch == "" {
			b.Fatalf("PlatformFromUname failed: %+v %v", p, err)
		}
	}
}

func BenchmarkPass11ExpandInstallTemplate(b *testing.B) {
	tmpl := "https://releases.example.com/kaji/{version}/kaji-{os}-{arch}.tar.gz?v={version}&platform={os}/{arch}"
	p := Platform{OS: "linux", Arch: "amd64"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		s := ExpandInstallTemplate(tmpl, "0.2.2.100", p)
		if len(s) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass11WithoutKnownHostsNotices_Clean(b *testing.B) {
	stderr := "ssh: connect to host 10.0.0.5 port 22: Connection refused\n"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if got := withoutKnownHostsNotices(stderr); got == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass11TargetArgs_WithKeys(b *testing.B) {
	t := Target{
		Host:           "ubuntu@10.0.0.5",
		SSHPort:        2222,
		DaemonPort:     6767,
		IdentityFile:   "/var/lib/kaji/id_ed25519",
		KnownHostsFile: "/var/lib/kaji/known_hosts",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		args, err := t.Args()
		if err != nil || len(args) == 0 {
			b.Fatalf("Args failed: %v", err)
		}
	}
}

func TestPass11SSHTunnelHelpersParity(t *testing.T) {
	for _, tc := range []struct {
		in     string
		wantOS string
		wantAr string
		ok     bool
	}{
		{"Linux x86_64\n", "linux", "amd64", true},
		{"  Darwin   arm64  \n", "darwin", "arm64", true},
		{"Linux aarch64", "linux", "arm64", true},
		{"Linux foo amd64", "linux", "amd64", true},
		{"Linux", "", "", false},
		{"FreeBSD amd64", "", "", false},
	} {
		p, err := PlatformFromUname(tc.in)
		if (err == nil) != tc.ok {
			t.Errorf("PlatformFromUname(%q): err=%v wantOK=%v", tc.in, err, tc.ok)
		}
		if tc.ok && (p.OS != tc.wantOS || p.Arch != tc.wantAr) {
			t.Errorf("PlatformFromUname(%q) = %+v, want %s/%s", tc.in, p, tc.wantOS, tc.wantAr)
		}
	}

	got := ExpandInstallTemplate("https://x/{version}/{os}/{arch}/{version}", "1.2.3", Platform{OS: "darwin", Arch: "arm64"})
	if got != "https://x/1.2.3/darwin/arm64/1.2.3" {
		t.Fatalf("ExpandInstallTemplate = %q", got)
	}
	if s := withoutKnownHostsNotices("  permission denied\n"); s != "permission denied" {
		t.Fatalf("withoutKnownHostsNotices clean = %q", s)
	}
	if s := withoutKnownHostsNotices("Warning: Permanently added 'x' to the list of known hosts.\nreal error\n"); s != "real error" {
		t.Fatalf("withoutKnownHostsNotices filtered = %q", s)
	}
}
