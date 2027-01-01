//go:build !js

package cloud

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// azureAt is Azure with a server of the test's own; signing in works as in cloudCases.
func azureAt(t *testing.T, handle func(action string, r *http.Request, body string) (int, string)) Provider {
	t.Helper()
	cases := cloudCases(t)
	c := cases[slices.IndexFunc(cases, func(c cloudCase) bool { return c.provider == "azure" })]
	fake := &fakeCloud{t: t}
	works := c.fake(fake)
	fake.handle = func(action string, r *http.Request, body string) (int, string) {
		if r.URL.Host == "login.microsoftonline.com" {
			return works(action, r, body)
		}
		return handle(action, r, body)
	}
	p, err := newAzure(c.credentials, &http.Client{Transport: fake})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// canonicalJSON sorts the names and drops the spaces. Numbers keep their digits, so that 128 and "128" differ.
func canonicalJSON(t *testing.T, text string) string {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	return jsonOf(v)
}

// TestAzureCreateRequests pins what is asked of Azure to the last field: the types of the parameters are those that azure_template.json declares, and ARM refuses others.
func TestAzureCreateRequests(t *testing.T) {
	const group = "/subscriptions/sub/resourcegroups/kaji-node-" + testNode
	const deployment = group + "/providers/Microsoft.Resources/deployments/kaji"
	for name, tc := range map[string]struct {
		zone, name   string
		zones, title string
	}{
		"any zone":         {zones: `[]`, title: "kaji-node-" + testNode},
		"a zone, and name": {zone: "2", name: "builder", zones: `["2"]`, title: "builder"},
	} {
		t.Run(name, func(t *testing.T) {
			sent := map[string]string{}
			p := azureAt(t, func(action string, r *http.Request, body string) (int, string) {
				if got := r.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("%s has the content type %q", action, got)
				}
				sent[action] = canonicalJSON(t, body)
				return 201, "{}"
			})
			err := p.Create(t.Context(), Request{
				NodeID: testNode, Image: "server", UserData: testUserData, PublicKey: "ssh-ed25519 TEST",
				Spec: protocol.CloudNodeSpec{Region: "eastus", Zone: tc.zone, Name: tc.name, InstanceType: "Standard_D4s_v5", DiskGB: 128},
			})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{
				"PUT " + group: `{"location":"eastus","tags":{"kaji-node":"` + testNode + `"}}`,
				"PUT " + deployment: `{"properties":{"mode":"Incremental","template":` + string(bytes.TrimSpace(azureTemplate)) + `,"parameters":{
					"size":{"value":"Standard_D4s_v5"},
					"sku":{"value":"server"},
					"zones":{"value":` + tc.zones + `},
					"diskGB":{"value":128},
					"publicKey":{"value":"ssh-ed25519 TEST"},
					"userData":{"value":"` + encodedUserData + `"},
					"tags":{"value":{"kaji-node":"` + testNode + `","Name":"` + tc.title + `"}}
				}}}`,
			}
			for action, body := range want {
				if got, want := sent[action], canonicalJSON(t, body); got != want {
					t.Errorf("%s sends\n%s\nwant\n%s", action, got, want)
				}
			}
			if len(sent) != len(want) {
				t.Errorf("%d requests, want %d: %v", len(sent), len(want), sent)
			}
		})
	}
}

// TestAzureCreateWhileOneRuns: a repeated request finds the deployment of the first one at work, which is no failure.
func TestAzureCreateWhileOneRuns(t *testing.T) {
	p := azureAt(t, func(action string, _ *http.Request, _ string) (int, string) {
		if strings.HasSuffix(action, "/deployments/kaji") {
			return 409, `{"error":{"code":"DeploymentActive","message":"The deployment with resource id 'kaji' cannot be saved, because this would overwrite an existing deployment which is still active."}}`
		}
		return 200, "{}"
	})
	if err := p.Create(t.Context(), Request{NodeID: testNode, Spec: protocol.CloudNodeSpec{Region: "eastus"}}); err != nil {
		t.Fatal(err)
	}
}

// TestAzureDeploymentStates: the reason of a failed deployment is the innermost one, and only missing capacity sends the node to another zone.
func TestAzureDeploymentStates(t *testing.T) {
	const failed = "the Azure deployment failed"
	nested := func(code, message string) string {
		return `{"code":"DeploymentFailed","message":"At least one resource deployment operation failed.","details":[{"code":"Conflict","message":"see details","details":[{"code":"` + code + `","message":"` + message + `"}]}]}`
	}
	for name, tc := range map[string]struct {
		state, err string
		want       Machine
	}{
		"no machine in the zone":  {"Failed", nested("ZonalAllocationFailed", "none left in zone 1"), Machine{Failure: failed + ": none left in zone 1", Full: true}},
		"size not in the region":  {"Failed", nested("SkuNotAvailable", "not for this subscription"), Machine{Failure: failed + ": not for this subscription", Full: true}},
		"code within the message": {"Failed", nested("BadRequest", "AllocationFailed: none left"), Machine{Failure: failed + ": AllocationFailed: none left", Full: true}},
		"second detail": {"Failed", `{"code":"DeploymentFailed","details":[{"code":"Conflict","message":"the network"},{"code":"AllocationFailed","message":"the machine"}]}`,
			Machine{Failure: failed + ": the network", Full: true}},
		"quota":                {"Failed", nested("QuotaExceeded", "more cores than approved"), Machine{Failure: failed + ": more cores than approved"}},
		"no message":           {"Failed", nested("InternalError", ""), Machine{Failure: failed + ": InternalError"}},
		"without details":      {"Failed", `{"code":"InvalidTemplate","message":"not valid"}`, Machine{Failure: failed + ": not valid"}},
		"empty detail":         {"Failed", `{"code":"DeploymentFailed","message":"it failed","details":[null]}`, Machine{Failure: failed + ": it failed"}},
		"without an error":     {"Failed", "null", Machine{Failure: failed}},
		"canceled":             {"Canceled", `{"code":"DeploymentCanceled","message":"somebody stopped it"}`, Machine{Failure: failed + ": somebody stopped it"}},
		"accepted":             {"Accepted", "null", Machine{}},
		"running":              {"Running", "null", Machine{}},
		"error before the end": {"Running", nested("AllocationFailed", "none left"), Machine{}},
	} {
		t.Run(name, func(t *testing.T) {
			p := azureAt(t, func(action string, _ *http.Request, _ string) (int, string) {
				switch {
				case strings.HasSuffix(action, "/deployments/kaji"):
					return 200, `{"properties":{"provisioningState":"` + tc.state + `","error":` + tc.err + `}}`
				case strings.HasPrefix(action, "GET ") && strings.HasSuffix(action, "/kaji-node-"+testNode):
					return 200, jsonOf(obj{"tags": obj{"kaji-node": testNode}, "properties": obj{"provisioningState": "Succeeded"}})
				}
				t.Errorf("unexpected request %s", action)
				return 500, "{}"
			})
			m, err := p.Find(t.Context(), Request{NodeID: testNode})
			if err != nil || m == nil || *m != tc.want {
				t.Fatalf("machine = %+v %v, want %+v", m, err, tc.want)
			}
		})
	}
}
