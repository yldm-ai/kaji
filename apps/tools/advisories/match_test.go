package main

import (
	"slices"
	"strings"
	"testing"
)

func TestTargets(t *testing.T) {
	goPkg := func(name string) pkg { return pkg{"Go", name} }
	otel := []pkg{goPkg("go.opentelemetry.io/otel"), goPkg("go.opentelemetry.io/otel/sdk")}
	for _, test := range []struct {
		about, ecosystem, name, repo string
		used                         []pkg
		// want has "name", "name?" when a person has to look, and "name>path" when the proxy decides.
		want []string
	}{
		{"the same name", "go", "github.com/Masterminds/Semver/v3 ", "masterminds/semver", []pkg{goPkg("github.com/masterminds/semver/v3")}, []string{"github.com/masterminds/semver/v3"}},
		{"another major version", "go", "github.com/dlclark/regexp2", "dlclark/regexp2", []pkg{goPkg("github.com/dlclark/regexp2/v2")}, []string{"github.com/dlclark/regexp2/v2"}},
		{"another major version on gopkg.in", "go", "gopkg.in/yaml.v2", "go-yaml/yaml", []pkg{goPkg("gopkg.in/yaml.v3")}, []string{"gopkg.in/yaml.v3"}},
		{"a path in the module", "go", "github.com/aws/aws-sdk-go-v2/service/s3", "aws/aws-sdk-go-v2", []pkg{goPkg("github.com/aws/aws-sdk-go-v2")}, []string{"github.com/aws/aws-sdk-go-v2>github.com/aws/aws-sdk-go-v2/service/s3"}},
		{"a path in the nearest module only", "go", "go.opentelemetry.io/otel/sdk/trace", "open-telemetry/opentelemetry-go", otel, []string{"go.opentelemetry.io/otel/sdk>go.opentelemetry.io/otel/sdk/trace"}},
		{"the module above", "go", " github.com/moby/moby/v2", "moby/moby", []pkg{goPkg("github.com/moby/moby/api"), goPkg("github.com/moby/moby/client")}, []string{"github.com/moby/moby/api?", "github.com/moby/moby/client?"}},
		{"the repository of a module with another path", "go", "github.com/charmbracelet/glamour", "charmbracelet/glamour", []pkg{goPkg("charm.land/glamour/v2")}, []string{"charm.land/glamour/v2?"}},
		{"another module of the repository", "go", "github.com/docker/compose/v2", "docker/cli", []pkg{goPkg("github.com/docker/cli")}, nil},
		{"an incomplete name", "go", "gorilla/websocket", "gorilla/websocket", []pkg{goPkg("github.com/gorilla/websocket")}, []string{"github.com/gorilla/websocket?"}},
		{"no name", "go", "", "grpc/grpc-go", []pkg{goPkg("google.golang.org/grpc"), {"npm", "grpc"}}, []string{"google.golang.org/grpc?"}},
		{"no ecosystem", "", "Docker Engine", "moby/moby", []pkg{goPkg("github.com/moby/moby/api")}, []string{"github.com/moby/moby/api?"}},
		{"npm", "npm", "js-yaml", "nodeca/js-yaml", []pkg{{"npm", "js-yaml"}}, []string{"js-yaml"}},
		{"another npm package", "npm", "seroval-plugins", "lxsmnsyc/seroval", []pkg{{"npm", "seroval"}}, nil},
		{"npm without a name", "npm", "", "nodeca/js-yaml", []pkg{{"npm", "js-yaml"}}, []string{"js-yaml?"}},
		{"a Go path in a repository that only npm uses", "go", "github.com/WebReflection/flatted/golang", "webreflection/flatted", []pkg{{"npm", "flatted"}}, nil},
		{"another ecosystem", "docker", "", "moby/moby", []pkg{goPkg("github.com/moby/moby/api")}, nil},
		{"another ecosystem", "rust", "flatted", "webreflection/flatted", []pkg{{"npm", "flatted"}}, nil},
	} {
		var v vulnerability
		v.Package.Ecosystem, v.Package.Name = test.ecosystem, test.name
		var got []string
		for _, found := range v.targets(test.repo, test.used, test.used) {
			name := found.pkg.name
			if found.review != "" {
				name += "?"
			}
			if found.path != "" {
				name += ">" + found.path
			}
			got = append(got, name)
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: %q finds %q, not %q", test.about, test.name, got, test.want)
		}
	}
}

func TestBetween(t *testing.T) {
	for _, test := range []struct{ module, path, want string }{
		{"github.com/a/b", "github.com/a/b/x/y", "github.com/a/b/x/y github.com/a/b/x"},
		{"github.com/a/b/v2", "github.com/A/b/x", "github.com/A/b/x"},
		// The module of the other major version is no reason to leave the advisory out.
		{"github.com/a/b", "github.com/a/b/v2/x", "github.com/a/b/v2/x"},
		{"gopkg.in/yaml.v3", "gopkg.in/yaml.v3/x", "gopkg.in/yaml.v3/x"},
	} {
		got := strings.Join(target{pkg: pkg{"Go", test.module}, path: test.path}.between(), " ")
		if got != test.want {
			t.Errorf("%s in %s: %s", test.path, test.module, got)
		}
	}
}

func TestConvert(t *testing.T) {
	used := []pkg{{"npm", "prettier"}}
	entry := func(text string) vulnerability {
		v := vulnerability{Range: text, Patched: "3.9.10"}
		v.Package.Ecosystem, v.Package.Name = "npm", "prettier"
		return v
	}
	findings := map[key]finding{}
	a := advisory{ID: "GHSA-4cm8-f57v-mqm6", CVE: "CVE-2026-1", Vulnerabilities: []vulnerability{entry("< 1.0.0"), entry("3.9.9 tested")}}
	records := convert(a, "prettier/prettier", used, used, findings)
	if len(records) != 2 || records[0].ID == records[1].ID || !slices.Equal(records[1].Aliases, []string{a.ID, a.CVE}) {
		t.Fatalf("records: %+v", records)
	}
	if review := findings[key{records[0].ID, used[0]}].review; review != "" {
		t.Errorf("a person has to look at a range that can be read: %s", review)
	}
	if review := findings[key{records[1].ID, used[0]}].review; !strings.Contains(review, `"3.9.9 tested" cannot be read`) {
		t.Errorf("nobody is told about the range that cannot be read: %q", review)
	}
	if e := records[1].Affected[0].Ranges[0].Events; len(e) != 1 || e[0]["introduced"] != "0" {
		t.Errorf("a range that cannot be read affects only %v", e)
	}

	a.Vulnerabilities = nil
	if records := convert(a, "prettier/prettier", used, used, findings); len(records) != 1 {
		t.Errorf("an advisory that names nothing gives %+v", records)
	}
	a.Withdrawn = "2026-12-01T00:00:00Z"
	if records := convert(a, "prettier/prettier", used, used, findings); len(records) != 0 {
		t.Errorf("a withdrawn advisory gives %+v", records)
	}
}
