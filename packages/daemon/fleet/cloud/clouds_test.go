//go:build !js

package cloud

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	testNode     = "0123456789ab"
	testUserData = "#cloud-config\ntest: true\n"
	testAddress  = "203.0.113.7"
)

// fakeCloud answers the HTTP requests of an SDK. A test's handler sees the name of the API action; nothing reaches the network.
type fakeCloud struct {
	t       *testing.T
	calls   []string
	created bool // the node's machine exists
	deleted string
	header  http.Header // of the responses, beside the content type
	handle  func(action string, r *http.Request, body string) (status int, response string)
}

func (f *fakeCloud) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	if r.Body != nil {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		_ = r.Body.Close()
		body = string(b)
	}
	// Some SDKs write header names in lower case, which Get does not find.
	for name, v := range r.Header {
		r.Header[http.CanonicalHeaderKey(name)] = v
	}
	action := r.Method + " " + r.URL.Path
	form, _ := url.ParseQuery(body)
	for _, name := range []string{r.Header.Get("X-Tc-Action"), r.Header.Get("X-Acs-Action"), r.URL.Query().Get("Action"), form.Get("Action"), r.Header.Get("X-Amz-Target")} {
		if name != "" {
			action = name[strings.LastIndex(name, ".")+1:]
			break
		}
	}
	f.calls = append(f.calls, action)
	status, response := f.handle(action, r, body)
	contentType := "application/json"
	if strings.HasPrefix(response, "<") {
		contentType = "text/xml"
	}
	header := http.Header{"Content-Type": {contentType}}
	maps.Copy(header, f.header)
	return &http.Response{StatusCode: status, Status: fmt.Sprint(status, " ", http.StatusText(status)), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: header, Body: io.NopCloser(strings.NewReader(response)), ContentLength: int64(len(response)), Request: r}, nil
}

func (f *fakeCloud) unexpected(action, body string) (int, string) {
	f.t.Errorf("unexpected request %s: %s", action, body)
	return 500, "{}"
}

// has checks that a request that creates a machine carries what every node needs, as text or as base64.
func (f *fakeCloud) has(body string, parts ...string) {
	f.t.Helper()
	if decoded, err := url.QueryUnescape(body); err == nil {
		body += "\n" + decoded
	}
	for _, part := range parts {
		if !strings.Contains(body, part) {
			f.t.Errorf("the request lacks %q: %s", part, body)
		}
	}
}

var encodedUserData = base64.StdEncoding.EncodeToString([]byte(testUserData))

type cloudCase struct {
	provider    string
	credentials map[string]string
	spec        protocol.CloudNodeSpec
	fake        func(f *fakeCloud) func(action string, r *http.Request, body string) (int, string)
	arch        string
	image       string
	zone        string
	zones       string              // the others of the region
	price       protocol.CloudPrice // without the note
	disk        int                 // 0 for the default
	deleted     string
}

func jsonOf(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

type obj = map[string]any

func gcpKey(t *testing.T) string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return jsonOf(obj{"type": "service_account", "project_id": "acme", "client_email": "kaji@acme.iam.gserviceaccount.com", "private_key_id": "1",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "token_uri": "https://oauth2.googleapis.com/token"})
}

func cloudCases(t *testing.T) []cloudCase {
	network := protocol.CloudNodeSpec{Subnet: "subnet-1", SecurityGroup: "sg-1"}
	return []cloudCase{
		{
			provider: "aws", credentials: map[string]string{"accessKeyId": "AKIATEST", "secretAccessKey": "secret"},
			arch: amd64, image: "resolve:ssm:/aws/service/canonical/ubuntu/server/24.04/stable/current/amd64/hvm/ebs-gp3/ami-id",
			price: protocol.CloudPrice{Known: true, Hourly: 0.0832, Currency: "USD"}, deleted: "i-node", zones: "ap-northeast-1a ap-northeast-1c",
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				instance := func(id, node string) string {
					return `<item><instancesSet><item><instanceId>` + id + `</instanceId><ipAddress>` + testAddress + `</ipAddress><tagSet><item><key>kaji-node</key><value>` + node + `</value></item></tagSet></item></instancesSet></item>`
				}
				return func(action string, r *http.Request, body string) (int, string) {
					switch action {
					case "DescribeInstanceTypes":
						return 200, `<DescribeInstanceTypesResponse><instanceTypeSet><item><instanceType>` + protocol.DefaultAWSInstanceType + `</instanceType><processorInfo><supportedArchitectures><item>x86_64</item></supportedArchitectures></processorInfo></item></instanceTypeSet></DescribeInstanceTypesResponse>`
					case "DescribeInstanceTypeOfferings":
						f.has(body, "LocationType=availability-zone")
						offering := func(zone string) string {
							return `<item><instanceType>` + protocol.DefaultAWSInstanceType + `</instanceType><location>` + zone + `</location></item>`
						}
						return 200, `<DescribeInstanceTypeOfferingsResponse><instanceTypeOfferingSet>` + offering("ap-northeast-1c") + offering("ap-northeast-1a") + `</instanceTypeOfferingSet></DescribeInstanceTypeOfferingsResponse>`
					case "GetProducts":
						f.has(body, protocol.DefaultAWSInstanceType, "ap-northeast-1")
						return 200, jsonOf(obj{"PriceList": []string{`{"terms":{"OnDemand":{"a":{"priceDimensions":{"b":{"unit":"Hrs","pricePerUnit":{"USD":"0.0832000000"}}}}}}}`}})
					case "DescribeVpcs":
						return 200, `<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-1</vpcId></item></vpcSet></DescribeVpcsResponse>`
					case "DescribeSecurityGroups":
						return 200, `<DescribeSecurityGroupsResponse><securityGroupInfo/></DescribeSecurityGroupsResponse>`
					case "CreateSecurityGroup":
						return 200, `<CreateSecurityGroupResponse><groupId>sg-new</groupId></CreateSecurityGroupResponse>`
					case "AuthorizeSecurityGroupIngress":
						return 400, `<Response><Errors><Error><Code>InvalidPermission.Duplicate</Code><Message>exists</Message></Error></Errors></Response>`
					case "RunInstances":
						f.has(body, encodedUserData, "ClientToken=kaji-node-"+testNode, "sg-new", "HttpTokens=required", "DeleteOnTermination=true", "VolumeSize=100")
						f.created = true
						return 200, `<RunInstancesResponse/>`
					case "DescribeInstances":
						set := instance("i-foreign", "another")
						if f.created {
							set += instance("i-node", testNode)
						}
						return 200, `<DescribeInstancesResponse><reservationSet>` + set + `</reservationSet></DescribeInstancesResponse>`
					case "TerminateInstances":
						form, _ := url.ParseQuery(body)
						f.created, f.deleted = false, form.Get("InstanceId.1")+form.Get("InstanceId.2")
						return 200, `<TerminateInstancesResponse/>`
					}
					return f.unexpected(action, body)
				}
			},
		},
		{
			provider: "gcp", credentials: map[string]string{"serviceAccount": gcpKey(t)},
			arch: amd64, image: "projects/ubuntu-os-cloud/global/images/family/ubuntu-2404-lts-amd64", zone: "us-central1-a", zones: "us-central1-b", spec: protocol.CloudNodeSpec{Region: "us-central1"},
			price: protocol.CloudPrice{Known: true, Hourly: 0.18, Currency: "USD"}, deleted: "kaji-node-" + testNode,
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				sku := func(description, unit, usage string, nanos int) obj {
					return obj{"description": description, "category": obj{"usageType": usage}, "serviceRegions": []string{"us-central1"}, "pricingInfo": []obj{
						{"pricingExpression": obj{"usageUnit": unit, "tieredRates": []obj{{"unitPrice": obj{"units": "0", "nanos": nanos}}}}}}}
				}
				return func(action string, r *http.Request, body string) (int, string) {
					instances := "/compute/v1/projects/acme/zones/us-central1-a/instances"
					switch {
					case r.URL.Host == "oauth2.googleapis.com":
						return 200, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`
					case strings.HasSuffix(action, "/aggregated/machineTypes"):
						machine := obj{"machineTypes": []obj{{"name": "e2-standard-4", "guestCpus": 4, "memoryMb": 16384}}}
						return 200, jsonOf(obj{"items": obj{"zones/us-central1-b": machine, "zones/us-central1-a": machine, "zones/us-central10-a": machine, "zones/europe-west1-b": machine}})
					case action == "GET /compute/v1/projects/acme/regions/us-central1":
						return 200, `{"quotas":[{"metric":"CPUS","limit":32,"usage":28},{"metric":"SSD_TOTAL_GB","limit":500,"usage":400}]}`
					case action == "GET /compute/v1/projects/acme":
						return 200, `{"quotas":[{"metric":"CPUS_ALL_REGIONS","limit":32,"usage":28}]}`
					case strings.HasSuffix(action, "/skus"):
						return 200, jsonOf(obj{"skus": []obj{
							sku("E2 Instance Core running in Americas", "h", "OnDemand", 25_000_000), sku("E2 Instance Ram running in Americas", "GiBy.h", "OnDemand", 5_000_000),
							sku("E2 Instance Core running in Americas", "h", "Preemptible", 1), sku("E2 Custom Instance Core running in Americas", "h", "OnDemand", 2),
						}})
					case action == "POST "+instances:
						f.has(body, "#cloud-config", `"kaji-node":"`+testNode+`"`, `"autoDelete":true`, "block-project-ssh-keys", `"diskSizeGb":"100"`)
						if f.created {
							return 409, `{"error":{"code":409,"message":"exists"}}`
						}
						f.created = true
						return 200, `{"name":"op","status":"RUNNING"}`
					case strings.HasSuffix(action, "/operations/op/wait"):
						return 200, `{"name":"op","status":"DONE"}`
					case action == "GET "+instances+"/kaji-node-"+testNode:
						if !f.created {
							return 404, `{"error":{"code":404,"message":"not found"}}`
						}
						return 200, jsonOf(obj{"labels": obj{"kaji-node": testNode}, "networkInterfaces": []obj{{"accessConfigs": []obj{{"natIP": testAddress}}}}})
					case strings.HasPrefix(action, "DELETE "+instances+"/"):
						f.created, f.deleted = false, strings.TrimPrefix(action, "DELETE "+instances+"/")
						return 200, `{"name":"op","status":"RUNNING"}`
					}
					return f.unexpected(action, body)
				}
			},
		},
		{
			provider: "azure", credentials: map[string]string{"tenantId": "11111111-1111-1111-1111-111111111111", "clientId": "c", "clientSecret": "s", "subscriptionId": "sub"},
			arch: amd64, image: "server", price: protocol.CloudPrice{Known: true, Hourly: 0.192, Currency: "USD"}, disk: 128, zones: azureZones, deleted: "kaji-node-" + testNode,
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				group := "/subscriptions/sub/resourcegroups/kaji-node-" + testNode
				deployment := group + "/providers/Microsoft.Resources/deployments/kaji"
				return func(action string, r *http.Request, body string) (int, string) {
					method, path, _ := strings.Cut(action, " ")
					path = strings.Replace(path, "resourceGroups", "resourcegroups", 1)
					switch {
					case strings.HasSuffix(path, "/instance"):
						return 200, jsonOf(obj{"tenant_discovery_endpoint": "https://login.microsoftonline.com/t/v2.0/.well-known/openid-configuration", "metadata": []obj{{"preferred_network": "login.microsoftonline.com", "preferred_cache": "login.windows.net", "aliases": []string{"login.microsoftonline.com"}}}})
					case strings.HasSuffix(path, "/openid-configuration"):
						base := "https://login.microsoftonline.com/11111111-1111-1111-1111-111111111111"
						return 200, jsonOf(obj{"authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "issuer": base + "/v2.0"})
					case strings.HasSuffix(path, "/token"):
						return 200, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`
					case r.URL.Host == "prices.azure.com":
						item := func(product, sku string, price float64) obj {
							return obj{"currencyCode": "USD", "unitOfMeasure": "1 Hour", "productName": product, "skuName": sku, "retailPrice": price}
						}
						return 200, jsonOf(obj{"Items": []obj{item("Dsv5 Series Windows", "D4s v5", 0.376), item("Dsv5 Series Cloud Services", "D4s v5", 0.376), item("Dsv5 Series", "D4s v5 Spot", 0.02), item("Dsv5 Series", "D4s v5", 0.192)}})
					case method == "HEAD":
						return 404, ""
					case method == "PUT" && path == group:
						f.has(body, `"kaji-node":"`+testNode+`"`)
						f.created = true
						return 201, "{}"
					case method == "PUT" && path == deployment:
						f.has(body, encodedUserData, "ssh-ed25519 TEST", "Standard_D4s_v5", `"diskGB":{"value":128}`)
						return 201, `{"properties":{"provisioningState":"Succeeded"}}`
					case !f.created:
						return 404, `{"error":{"code":"ResourceGroupNotFound","message":"none"}}`
					case method == "GET" && path == group:
						return 200, jsonOf(obj{"tags": obj{"kaji-node": testNode}, "properties": obj{"provisioningState": "Succeeded"}})
					case method == "GET" && path == deployment:
						return 200, jsonOf(obj{"properties": obj{"provisioningState": "Succeeded", "outputs": obj{"address": obj{"type": "String", "value": testAddress}}}})
					case method == "GET" && path == group+"/providers/Microsoft.Compute/virtualMachines/kaji/instanceView":
						return 200, `{"statuses":[{"code":"ProvisioningState/succeeded"},{"code":"PowerState/running"}]}`
					case method == "DELETE" && path == group:
						f.created, f.deleted = false, "kaji-node-"+testNode
						return 200, ""
					}
					return f.unexpected(action, body)
				}
			},
		},
		{
			provider: "aliyun", credentials: map[string]string{"accessKeyId": "id", "accessKeySecret": "secret"}, spec: network,
			arch: amd64, image: "ubuntu_24_04", price: protocol.CloudPrice{Known: true, Hourly: 0.7, Currency: "CNY"}, deleted: "i-node",
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				instance := func(id, node string) obj {
					return obj{"InstanceId": id, "PublicIpAddress": obj{"IpAddress": []string{testAddress}}, "Tags": obj{"Tag": []obj{{"TagKey": "kaji-node", "TagValue": node}}}}
				}
				return func(action string, r *http.Request, body string) (int, string) {
					request := r.URL.RawQuery + "&" + body
					switch action {
					case "DescribeInstanceTypes":
						return 200, `{"InstanceTypes":{"InstanceType":[{"InstanceTypeId":"ecs.g7.large","CpuArchitecture":"X86"}]}}`
					case "DescribeImageFromFamily":
						f.has(request, "acs:ubuntu_24_04_x64")
						return 200, `{"Image":{"ImageId":"ubuntu_24_04"}}`
					case "DescribePrice":
						return 200, `{"PriceInfo":{"Price":{"TradePrice":0.7,"Currency":"CNY"}}}`
					case "RunInstances":
						f.has(request, encodedUserData, "kaji-node-"+testNode, "subnet-1", "sg-1", "PostPaid", testNode)
						f.created = true
						return 200, `{}`
					case "DescribeInstances":
						list := []obj{instance("i-foreign", "another")}
						if f.created {
							list = append(list, instance("i-node", testNode))
						}
						return 200, jsonOf(obj{"Instances": obj{"Instance": list}})
					case "DeleteInstance":
						f.has(request, "Force=true")
						q, _ := url.ParseQuery(request)
						f.created, f.deleted = false, q.Get("InstanceId")
						return 200, `{}`
					}
					return f.unexpected(action, request)
				}
			},
		},
		{
			provider: "tencent", credentials: map[string]string{"secretId": "id", "secretKey": "secret"}, spec: protocol.CloudNodeSpec{SecurityGroup: "sg-1"},
			arch: amd64, image: "img-plain", zone: "ap-guangzhou-6", price: protocol.CloudPrice{Known: true, Hourly: 0.45, Currency: "CNY"}, deleted: "ins-node",
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				instance := func(id, node string) obj {
					return obj{"InstanceId": id, "InstanceState": "RUNNING", "PublicIpAddresses": []string{testAddress}, "Tags": []obj{{"Key": "kaji-node", "Value": node}}}
				}
				image := func(id, os string, cloudInit bool) obj {
					return obj{"ImageId": id, "OsName": os, "Architecture": "x86_64", "IsSupportCloudinit": cloudInit}
				}
				answer := func(v obj) (int, string) { return 200, jsonOf(obj{"Response": v}) }
				return func(action string, r *http.Request, body string) (int, string) {
					switch action {
					case "DescribeInstanceTypeConfigs":
						return answer(obj{"InstanceTypeConfigSet": []obj{{"Zone": "ap-guangzhou-6"}}})
					case "DescribeImages":
						return answer(obj{"ImageSet": []obj{image("img-old", "Ubuntu 22.04", true), image("img-bare", "Ubuntu 24.04", false), image("img-gpu", "Ubuntu 24.04 with driver", true), image("img-plain", "Ubuntu 24.04 LTS", true)}})
					case "InquiryPriceRunInstances":
						return answer(obj{"Price": obj{"InstancePrice": obj{"UnitPrice": 0.5, "UnitPriceDiscount": 0.45, "ChargeUnit": "HOUR"}}})
					case "RunInstances":
						f.has(body, encodedUserData, `"ClientToken":"kaji-node-`+testNode, "sg-1", `"Value":"`+testNode+`"`, "POSTPAID_BY_HOUR")
						f.created = true
						return answer(obj{})
					case "DescribeInstances":
						list := []obj{instance("ins-foreign", "another")}
						if f.created {
							list = append(list, instance("ins-node", testNode))
						}
						return answer(obj{"InstanceSet": list})
					case "TerminateInstances":
						var in struct{ InstanceIds []string }
						_ = json.Unmarshal([]byte(body), &in)
						f.created, f.deleted = false, strings.Join(in.InstanceIds, ",")
						return answer(obj{})
					}
					return f.unexpected(action, body)
				}
			},
		},
		{
			provider: "volcengine", credentials: map[string]string{"accessKeyId": "id", "secretAccessKey": "secret"}, spec: network,
			arch: amd64, image: "image-plain", zone: "cn-beijing-a", deleted: "i-node",
			fake: func(f *fakeCloud) func(string, *http.Request, string) (int, string) {
				instance := func(id, node string) obj {
					return obj{"InstanceId": id, "Status": "RUNNING", "EipAddress": obj{"IpAddress": testAddress}, "Tags": []obj{{"Key": "kaji-node", "Value": node}}}
				}
				answer := func(v obj) (int, string) {
					return 200, jsonOf(obj{"ResponseMetadata": obj{"RequestId": "r"}, "Result": v})
				}
				return func(action string, r *http.Request, body string) (int, string) {
					request := r.URL.RawQuery + "&" + body
					switch action {
					case "DescribeSubnetAttributes":
						return answer(obj{"SubnetId": "subnet-1", "ZoneId": "cn-beijing-a"})
					case "DescribeImages":
						image := func(id, name, version string) obj {
							return obj{"ImageId": id, "ImageName": name, "PlatformVersion": version, "Architecture": "amd64"}
						}
						return answer(obj{"Images": []obj{image("image-old", "Ubuntu", "22.04"), image("image-gpu", "Ubuntu 24.04 with GPU driver", "24.04"), image("image-plain", "Ubuntu 24.04 64 bit", "24.04")}})
					case "RunInstances":
						f.has(request, encodedUserData, "kaji-node-"+testNode, "subnet-1", "sg-1", "PostPaid", testNode)
						f.created = true
						return answer(obj{})
					case "DescribeInstances":
						list := []obj{instance("i-foreign", "another")}
						if f.created {
							list = append(list, instance("i-node", testNode))
						}
						return answer(obj{"Instances": list})
					case "DeleteInstance":
						q, _ := url.ParseQuery(request)
						f.created, f.deleted = false, q.Get("InstanceId")
						return answer(obj{})
					}
					return f.unexpected(action, request)
				}
			},
		},
	}
}

// TestClouds takes a machine through its life at every provider. Each fake also lists a machine of someone else, whatever the filter asked for.
func TestClouds(t *testing.T) {
	cases := cloudCases(t)
	if len(cases) != len(catalog) {
		t.Fatalf("%d providers are tested, %d exist", len(cases), len(catalog))
	}
	for _, c := range cases {
		t.Run(c.provider, func(t *testing.T) {
			ctx := t.Context()
			e, err := lookup(c.provider)
			if err != nil {
				t.Fatal(err)
			}
			credentials, err := e.checkCredentials(c.credentials)
			if err != nil {
				t.Fatal(err)
			}
			fake := &fakeCloud{t: t}
			fake.handle = c.fake(fake)
			p, err := e.open(credentials, &http.Client{Transport: fake})
			if err != nil {
				t.Fatal(err)
			}
			c.spec.Provider = c.provider
			spec, err := e.complete(c.spec)
			if err != nil {
				t.Fatal(err)
			}
			offer, err := p.Offer(ctx, spec)
			if err != nil {
				t.Fatal(err)
			}
			if offer.Price.Note == "" {
				t.Error("the price does not say what it leaves out")
			}
			offer.Price.Note = ""
			spec.Zone, spec.DiskGB = c.zone, cmp.Or(c.disk, spec.DiskGB)
			if want := (Offer{Spec: spec, Arch: c.arch, Image: c.image, Price: c.price, Zones: c.zones}); offer != want {
				t.Fatalf("offer = %+v, want %+v", offer, want)
			}
			if fake.created {
				t.Fatal("an offer created a machine")
			}
			r := Request{NodeID: testNode, Spec: offer.Spec, Arch: offer.Arch, Image: offer.Image}
			if m, err := p.Find(ctx, r); err != nil || m != nil {
				t.Fatalf("before the request: %+v %v", m, err)
			}
			if err := p.Destroy(ctx, r); err != nil || fake.deleted != "" {
				t.Fatalf("destroying nothing deleted %q: %v", fake.deleted, err)
			}
			create := r
			create.UserData, create.PublicKey = testUserData, "ssh-ed25519 TEST"
			for range 2 { // a repeated request is not an error
				if err := p.Create(ctx, create); err != nil {
					t.Fatal(err)
				}
			}
			if m, err := p.Find(ctx, r); err != nil || m == nil || m.Address != testAddress || m.Failure != "" {
				t.Fatalf("machine = %+v %v", m, err)
			}
			if err := p.Destroy(ctx, r); err != nil {
				t.Fatal(err)
			}
			if fake.deleted != c.deleted {
				t.Fatalf("deleted %q, want %q", fake.deleted, c.deleted)
			}
			if m, err := p.Find(ctx, r); err != nil || m != nil {
				t.Fatalf("after the destruction: %+v %v", m, err)
			}
		})
	}
}

// TestCloudErrorsAreNotAbsence: if a failed lookup looked like a missing machine, the daemon would forget machines that cost money.
func TestCloudErrorsAreNotAbsence(t *testing.T) {
	for _, c := range cloudCases(t) {
		t.Run(c.provider, func(t *testing.T) {
			e, _ := lookup(c.provider)
			fake := &fakeCloud{t: t, created: true}
			answer := c.fake(fake)
			fake.handle = func(action string, r *http.Request, body string) (int, string) {
				if strings.Contains(r.URL.Host, "oauth2.") || strings.Contains(r.URL.Host, "login.") {
					return answer(action, r, body)
				}
				switch c.provider {
				case "aws":
					return 403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>denied</Message></Error></Errors></Response>`
				case "tencent":
					return 200, `{"Response":{"Error":{"Code":"UnauthorizedOperation","Message":"denied"}}}`
				case "volcengine":
					return 403, `{"ResponseMetadata":{"Error":{"Code":"AccessDenied","Message":"denied"}}}`
				}
				return 403, `{"Code":"Forbidden","Message":"denied","error":{"code":403,"message":"denied"}}`
			}
			p, err := e.open(c.credentials, &http.Client{Transport: fake})
			if err != nil {
				t.Fatal(err)
			}
			c.spec.Provider = c.provider
			spec, err := e.complete(c.spec)
			if err != nil {
				t.Fatal(err)
			}
			spec.Zone = c.zone
			r := Request{NodeID: testNode, Spec: spec}
			if m, err := p.Find(t.Context(), r); err == nil {
				t.Errorf("a refused lookup found %+v without an error", m)
			}
			if err := p.Destroy(t.Context(), r); err == nil {
				t.Error("a refused lookup counts as destroyed")
			}
		})
	}
}

func TestCompleteSpec(t *testing.T) {
	aws, _ := lookup("aws")
	aliyun, _ := lookup("aliyun")
	s, err := aws.complete(protocol.CloudNodeSpec{Provider: "aws"})
	if err != nil || s.Region != "ap-northeast-1" || s.InstanceType != protocol.DefaultAWSInstanceType || s.DiskGB != defaultDiskGB || s.IdleMinutes != defaultIdleMinutes {
		t.Fatalf("defaults = %+v %v", s, err)
	}
	if s, err := aws.complete(protocol.CloudNodeSpec{IdleMinutes: protocol.CloudIdleNever}); err != nil || s.IdleMinutes != protocol.CloudIdleNever {
		t.Fatalf("never = %+v %v", s, err)
	}
	for name, bad := range map[string]protocol.CloudNodeSpec{
		"region with a host": {Region: "evil.example"}, "region with a path": {Region: "a/b"}, "quote": {InstanceType: "t3'large"},
		"small disk": {DiskGB: 5}, "huge disk": {DiskGB: 5000}, "short idle": {IdleMinutes: 1}, "negative idle": {IdleMinutes: -2},
	} {
		if s, err := aws.complete(bad); err == nil {
			t.Errorf("%s was accepted: %+v", name, s)
		}
	}
	if _, err := aliyun.complete(protocol.CloudNodeSpec{Subnet: "vsw-1"}); err == nil || !strings.Contains(err.Error(), "security group") {
		t.Errorf("a missing security group: %v", err)
	}
}

func TestCheckCredentials(t *testing.T) {
	aws, _ := lookup("aws")
	if _, err := aws.checkCredentials(map[string]string{"accessKeyId": "a"}); err == nil {
		t.Error("a missing secret was accepted")
	}
	_, err := aws.checkCredentials(map[string]string{"accessKeyId": "a", "secretAccessKey": "s3cret", "sessionToken": "t0ken"})
	if err == nil || strings.Contains(err.Error(), "t0ken") || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("an unknown field: %v", err)
	}
	if _, err := newGCP(map[string]string{"serviceAccount": `{"type":"external_account","credential_source":{"executable":{"command":"touch /tmp/x"}}}`}, http.DefaultClient); err == nil {
		t.Error("a credential file that runs a command was accepted")
	}
}

// TestAWSPause: a stopped machine is still there, without an address, and can be started again.
func TestAWSPause(t *testing.T) {
	state := "running"
	fake := &fakeCloud{t: t}
	fake.handle = func(action string, _ *http.Request, body string) (int, string) {
		switch action {
		case "DescribeInstances":
			return 200, `<DescribeInstancesResponse><reservationSet><item><instancesSet><item><instanceId>i-node</instanceId><instanceState><name>` + state + `</name></instanceState><tagSet><item><key>kaji-node</key><value>` + testNode + `</value></item></tagSet></item></instancesSet></item></reservationSet></DescribeInstancesResponse>`
		case "StopInstances":
			fake.has(body, "i-node")
			state = "stopped"
			return 200, `<StopInstancesResponse/>`
		case "StartInstances":
			fake.has(body, "i-node")
			state = "pending"
			return 200, `<StartInstancesResponse/>`
		}
		return fake.unexpected(action, body)
	}
	p, err := newAWS(map[string]string{"accessKeyId": "AKIATEST", "secretAccessKey": "secret"}, &http.Client{Transport: fake})
	if err != nil {
		t.Fatal(err)
	}
	stopAndStart(t, p, protocol.CloudNodeSpec{Region: "us-east-1"})
}

// TestGCPStopsAndStarts: a machine that is stopped has no address, and a start without capacity fails only with its operation.
func TestGCPStopsAndStarts(t *testing.T) {
	fake := &fakeCloud{t: t}
	status, full := "RUNNING", false
	const machine = "/compute/v1/projects/acme/zones/us-central1-a/instances/kaji-node-" + testNode
	fake.handle = func(action string, r *http.Request, body string) (int, string) {
		switch {
		case r.URL.Host == "oauth2.googleapis.com":
			return 200, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`
		case action == "GET "+machine:
			return 200, jsonOf(obj{"status": status, "labels": obj{"kaji-node": testNode}, "networkInterfaces": []obj{{"accessConfigs": []obj{{"natIP": testAddress}}}}})
		case action == "POST "+machine+"/stop":
			status = "TERMINATED"
			return 200, `{"name":"op","status":"RUNNING"}`
		case action == "POST "+machine+"/start":
			if !full {
				status = "RUNNING"
			}
			return 200, `{"name":"op","status":"RUNNING"}`
		case strings.HasSuffix(action, "/operations/op/wait"):
			if full {
				return 200, `{"name":"op","status":"DONE","error":{"errors":[{"code":"ZONE_RESOURCE_POOL_EXHAUSTED","message":"no capacity"}]}}`
			}
			return 200, `{"name":"op","status":"DONE"}`
		}
		return fake.unexpected(action, body)
	}
	p, err := newGCP(map[string]string{"serviceAccount": gcpKey(t)}, &http.Client{Transport: fake})
	if err != nil {
		t.Fatal(err)
	}
	spec := protocol.CloudNodeSpec{Region: "us-central1", Zone: "us-central1-a"}
	stopAndStart(t, p, spec)
	status, full = "TERMINATED", true
	r := Request{NodeID: testNode, Spec: spec}
	if m, err := p.Find(t.Context(), r); err != nil || m.Address != "" {
		t.Fatalf("a stopped machine = %+v %v", m, err)
	}
	if err := p.(Pauser).Start(t.Context(), r); err == nil || !strings.Contains(err.Error(), "no capacity") {
		t.Fatalf("a start without capacity: %v", err)
	}
}

// TestGCPTellsAFullZoneFromOtherFailures: only a zone without machines is a reason to ask another zone, a used up quota holds for all of them.
func TestGCPTellsAFullZoneFromOtherFailures(t *testing.T) {
	for code, full := range map[string]bool{"ZONE_RESOURCE_POOL_EXHAUSTED": true, "ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS": true, "QUOTA_EXCEEDED": false} {
		fake := &fakeCloud{t: t}
		fake.handle = func(action string, r *http.Request, body string) (int, string) {
			switch {
			case r.URL.Host == "oauth2.googleapis.com":
				return 200, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`
			case action == "POST /compute/v1/projects/acme/zones/us-central1-a/instances":
				return 200, `{"name":"op","status":"RUNNING"}`
			case strings.HasSuffix(action, "/operations/op/wait"):
				return 200, jsonOf(obj{"name": "op", "status": "DONE", "error": obj{"errors": []obj{{"code": code, "message": "refused"}}}})
			}
			return fake.unexpected(action, body)
		}
		p, err := newGCP(map[string]string{"serviceAccount": gcpKey(t)}, &http.Client{Transport: fake})
		if err != nil {
			t.Fatal(err)
		}
		err = p.Create(t.Context(), Request{NodeID: testNode, Spec: protocol.CloudNodeSpec{Region: "us-central1", Zone: "us-central1-a", InstanceType: "e2-standard-2", DiskGB: 40}})
		if err == nil || err.Error() != "refused" || errors.As(err, new(noCapacityError)) != full {
			t.Errorf("%s: %T %v", code, err, err)
		}
	}
}

// TestGCPRefusesAtOnce: a full zone can be the answer to the request itself, and a used up quota is none.
func TestGCPRefusesAtOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		answer string
		full   bool
	}{
		"full":   {503, `{"error":{"code":503,"message":"The zone 'projects/acme/zones/us-central1-a' does not have enough resources available to fulfill the request. Try a different zone, or try again later."}}`, true},
		"reason": {503, `{"error":{"code":503,"message":"try later","errors":[{"reason":"ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS","message":"try later"}]}}`, true},
		"quota":  {403, `{"error":{"code":403,"message":"Quota 'SSD_TOTAL_GB' exceeded. Limit: 500.0 in region us-central1.","errors":[{"reason":"quotaExceeded","message":"Quota 'SSD_TOTAL_GB' exceeded."}]}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeCloud{t: t}
			fake.handle = func(action string, r *http.Request, body string) (int, string) {
				if r.URL.Host == "oauth2.googleapis.com" {
					return 200, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`
				}
				return tc.status, tc.answer
			}
			p, err := newGCP(map[string]string{"serviceAccount": gcpKey(t)}, &http.Client{Transport: fake})
			if err != nil {
				t.Fatal(err)
			}
			err = p.Create(t.Context(), Request{NodeID: testNode, Spec: protocol.CloudNodeSpec{Region: "us-central1", Zone: "us-central1-a", InstanceType: "e2-standard-4", DiskGB: 100}})
			if err == nil || errors.As(err, new(noCapacityError)) != tc.full {
				t.Fatalf("%T %v", err, err)
			}
		})
	}
}

// TestGCPQuotaIsReadBeforeTheRequest: what does not fit is refused with the numbers, and quotas that cannot be read refuse nothing.
func TestGCPQuotaIsReadBeforeTheRequest(t *testing.T) {
	quotas := func(metric string, limit, usage int) string {
		return jsonOf(obj{"quotas": []obj{{"metric": metric, "limit": limit, "usage": usage}}})
	}
	for name, tc := range map[string]struct {
		machine, region, project, want string
	}{
		"room":        {"e2-standard-4", quotas("CPUS", 32, 28), quotas("CPUS_ALL_REGIONS", 32, 28), ""},
		"cores":       {"e2-standard-4", quotas("CPUS", 32, 30), "", "CPUS in us-central1 has 30 of 32 in use, and this machine needs 4"},
		"own cores":   {"n2-standard-4", quotas("N2_CPUS", 8, 8), "", "N2_CPUS in us-central1 has 8 of 8 in use"},
		"other cores": {"n2-standard-4", quotas("CPUS", 32, 32), "", ""},
		"disks":       {"e2-standard-4", quotas("SSD_TOTAL_GB", 500, 450), "", "SSD_TOTAL_GB in us-central1 has 450 of 500 in use, and this machine needs 100"},
		"project":     {"e2-standard-4", "", quotas("CPUS_ALL_REGIONS", 32, 32), "CPUS_ALL_REGIONS in all regions has 32 of 32 in use"},
		"not told":    {"e2-standard-4", "", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			answer := func(body string) (int, string) {
				if body == "" {
					return 403, `{"error":{"code":403,"message":"not allowed"}}`
				}
				return 200, body
			}
			fake := &fakeCloud{t: t}
			fake.handle = func(action string, r *http.Request, body string) (int, string) {
				switch action {
				case "GET /compute/v1/projects/acme/regions/us-central1":
					return answer(tc.region)
				case "GET /compute/v1/projects/acme":
					return answer(tc.project)
				}
				return 200, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`
			}
			p, err := newGCP(map[string]string{"serviceAccount": gcpKey(t)}, &http.Client{Transport: fake})
			if err != nil {
				t.Fatal(err)
			}
			err = p.(gcpCloud).quota(t.Context(), protocol.CloudNodeSpec{Region: "us-central1", InstanceType: tc.machine, DiskGB: 100}, 4)
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
}

// TestAzureStopsAndStarts: stopping gives the machine back, a start without capacity fails only with its operation, and a machine that somebody deleted is not listed although its group is left.
func TestAzureStopsAndStarts(t *testing.T) {
	const group = "/subscriptions/sub/resourceGroups/kaji-node-" + testNode
	const machine = group + "/providers/Microsoft.Compute/virtualMachines/kaji"
	c := cloudCases(t)[slices.IndexFunc(cloudCases(t), func(c cloudCase) bool { return c.provider == "azure" })]
	fake := &fakeCloud{t: t}
	power, full := "running", false
	answer := c.fake(fake)
	fake.handle = func(action string, r *http.Request, body string) (int, string) {
		fake.header = nil
		switch {
		case r.URL.Host == "login.microsoftonline.com":
			return answer(action, r, body)
		case strings.EqualFold(action, "GET "+group):
			return 200, jsonOf(obj{"tags": obj{"kaji-node": testNode}, "properties": obj{"provisioningState": "Succeeded"}})
		case strings.HasSuffix(action, "/deployments/kaji"):
			return 200, jsonOf(obj{"properties": obj{"provisioningState": "Succeeded", "outputs": obj{"address": obj{"type": "String", "value": testAddress}}}})
		case strings.EqualFold(action, "GET "+machine+"/instanceView"):
			if power == "" {
				return 404, `{"error":{"code":"ResourceNotFound","message":"none"}}`
			}
			return 200, jsonOf(obj{"statuses": []obj{{"code": "ProvisioningState/succeeded"}, {"code": "PowerState/" + power}}})
		case strings.EqualFold(action, "POST "+machine+"/deallocate"):
			power = "deallocating"
			fake.header = http.Header{"Azure-Asyncoperation": {"https://management.azure.com/op"}}
			return 202, ""
		case strings.EqualFold(action, "POST "+machine+"/start"):
			fake.header = http.Header{"Azure-Asyncoperation": {"https://management.azure.com/op"}}
			return 202, ""
		case action == "GET /op":
			if full {
				return 200, `{"status":"Failed","error":{"code":"AllocationFailed","message":"no capacity"}}`
			}
			power = "running"
			return 200, `{"status":"Succeeded"}`
		}
		return fake.unexpected(action, body)
	}
	p, err := newAzure(c.credentials, &http.Client{Transport: fake})
	if err != nil {
		t.Fatal(err)
	}
	spec := protocol.CloudNodeSpec{Region: "eastus"}
	stopAndStart(t, p, spec)
	r := Request{NodeID: testNode, Spec: spec}
	power = "stopped" // shut down from within, which goes on costing money
	if m, err := p.Find(t.Context(), r); err != nil || m == nil || m.Stopped {
		t.Fatalf("a machine that shut down = %+v %v", m, err)
	}
	if err := p.(Pauser).Stop(t.Context(), r); err != nil || power != "deallocating" {
		t.Fatalf("it is %s after a stop: %v", power, err)
	}
	power, full = "deallocated", true
	if err := p.(Pauser).Start(t.Context(), r); err == nil || !strings.Contains(err.Error(), "no capacity") {
		t.Fatalf("a start without capacity: %v", err)
	}
	power = ""
	if m, err := p.Find(t.Context(), r); err != nil || m != nil {
		t.Fatalf("a deleted machine = %+v %v", m, err)
	}
}

func stopAndStart(t *testing.T, p Provider, spec protocol.CloudNodeSpec) {
	t.Helper()
	r := Request{NodeID: testNode, Spec: spec}
	for _, step := range []struct {
		do      func(context.Context, Request) error
		stopped bool
	}{{p.(Pauser).Stop, true}, {p.(Pauser).Start, false}} {
		if err := step.do(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if m, err := p.Find(t.Context(), r); err != nil || m == nil || m.Stopped != step.stopped {
			t.Fatalf("machine = %+v %v, want stopped = %v", m, err, step.stopped)
		}
	}
}

// TestFullZoneIsNoOtherRefusal: only what another zone may have leads there. A used up quota holds for all of them.
func TestFullZoneIsNoOtherRefusal(t *testing.T) {
	refusal := map[string]func(code, message string) string{
		"aws": func(code, message string) string {
			return `<Response><Errors><Error><Code>` + code + `</Code><Message>` + message + `</Message></Error></Errors></Response>`
		},
		"azure": func(code, message string) string {
			return jsonOf(obj{"error": obj{"code": "InvalidTemplateDeployment", "message": "see details", "details": []obj{{"code": code, "message": message}}}})
		},
	}
	for _, tc := range []struct {
		provider, code, message string
		full                    bool
	}{
		{"aws", "InsufficientInstanceCapacity", "none left", true},
		{"aws", "Unsupported", "not in this zone", true},
		{"aws", "MissingInput", "No default subnet for availability zone", true},
		{"aws", "MissingInput", "no image", false},
		{"aws", "VcpuLimitExceeded", "more than your quota", false},
		{"aws", "UnauthorizedOperation", "not allowed", false},
		{"aws", "PendingVerification", "the account is being checked", false},
		{"azure", "SkuNotAvailable", "not in zone 1", true},
		{"azure", "ZonalAllocationFailed", "none left", true},
		{"azure", "QuotaExceeded", "more cores than approved", false},
	} {
		t.Run(tc.provider+" "+tc.code, func(t *testing.T) {
			for _, c := range cloudCases(t) {
				if c.provider != tc.provider {
					continue
				}
				e, _ := lookup(c.provider)
				credentials, err := e.checkCredentials(c.credentials)
				if err != nil {
					t.Fatal(err)
				}
				fake := &fakeCloud{t: t}
				works := c.fake(fake)
				fake.handle = func(action string, r *http.Request, body string) (int, string) {
					if action == "RunInstances" || strings.HasPrefix(action, "PUT ") && strings.Contains(action, "/deployments/") {
						return 400, refusal[tc.provider](tc.code, tc.message)
					}
					return works(action, r, body)
				}
				p, err := e.open(credentials, &http.Client{Transport: fake})
				if err != nil {
					t.Fatal(err)
				}
				c.spec.Provider, c.spec.Zone = c.provider, "1"
				spec, err := e.complete(c.spec)
				if err != nil {
					t.Fatal(err)
				}
				err = p.Create(t.Context(), Request{NodeID: testNode, Spec: spec, Arch: amd64, Image: c.image, UserData: testUserData, PublicKey: "ssh-ed25519 TEST"})
				if refused := tc.code == "UnauthorizedOperation"; errors.As(err, new(typeRefusedError)) != refused {
					t.Fatalf("type refused = %v, want %v: %v", !refused, refused, err)
				}
				if err == nil || errors.As(err, new(noCapacityError)) != tc.full {
					t.Fatalf("full = %v, want %v: %v", !tc.full, tc.full, err)
				}
			}
		})
	}
}
