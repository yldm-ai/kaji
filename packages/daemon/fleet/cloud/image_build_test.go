//go:build !js

package cloud

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// builder is a provider that makes images. A machine needs one more look until it has stopped, and an image until it is ready.
type builder struct {
	fakeProvider
	images  *[]protocol.CloudImage
	looks   *int
	refusal *error
	broken  bool
}

func (b builder) Create(ctx context.Context, r Request) error {
	if err := b.fakeProvider.Create(ctx, r); err != nil {
		return err
	}
	if *b.refusal != nil {
		_ = b.fakeProvider.Destroy(ctx, r)
		return *b.refusal
	}
	return nil
}

func (b builder) ResolveImage(context.Context, protocol.CloudNodeSpec, string, string) (string, error) {
	return "", errors.New("no image")
}

func (b builder) CreateImage(_ context.Context, r Request, family, name string) (string, error) {
	defer b.w.lock()()
	if !b.w.stopped[r.NodeID] {
		return "", errors.New("the machine runs")
	}
	if *b.looks++; *b.looks == 1 {
		return "", nil
	}
	*b.images = append([]protocol.CloudImage{{ID: "ami-new", Name: name, Layer: r.Spec.Image, Arch: r.Arch, State: protocol.CloudImagePending}}, *b.images...)
	return "ami-new", nil
}

func (b builder) Images(context.Context, string) ([]protocol.CloudImage, error) {
	defer b.w.lock()()
	out := slices.Clone(*b.images)
	for i := range *b.images {
		if (*b.images)[i].State == protocol.CloudImagePending {
			(*b.images)[i].State = protocol.CloudImageReady
			if b.broken {
				(*b.images)[i].State, (*b.images)[i].Error = "failed", "disk full"
			}
		}
	}
	return out, nil
}

func (b builder) RemoveImage(_ context.Context, _, id string) error {
	defer b.w.lock()()
	*b.images = slices.DeleteFunc(*b.images, func(i protocol.CloudImage) bool { return i.ID == id })
	return nil
}

func imageIDs(images []protocol.CloudImage) string {
	ids := make([]string, len(images))
	for i, image := range images {
		ids[i] = image.ID
	}
	return strings.Join(ids, " ")
}

func newBuilder(w *world) builder {
	ready := func(id, layer string) protocol.CloudImage {
		return protocol.CloudImage{ID: id, Layer: layer, Arch: amd64, State: protocol.CloudImageReady}
	}
	return builder{fakeProvider: fakeProvider{w, "me"}, images: &[]protocol.CloudImage{ready("ami-2", "go"), ready("ami-base", "base"), ready("ami-1", "go")}, looks: new(int), refusal: new(error)}
}

// build orders the image of go.
func build(t *testing.T, m *Manager, b builder) (protocol.CloudNode, error) {
	t.Helper()
	m.o.Open = func(string, map[string]string) (Provider, error) { return b, nil }
	if err := m.Login(t.Context(), login("me")); err != nil {
		t.Fatal(err)
	}
	q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", Image: "go", BuildsImage: true}})
	if err != nil {
		return protocol.CloudNode{}, err
	}
	if q.Spec.DiskGB != minDiskGB || q.EveryAPIQuotaUSD != 0 || !q.Spec.BuildsImage {
		t.Errorf("quote = %+v", q)
	}
	return m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
}

// TestDaemonBuildsAnImage: the machine gets the tools, loses its account, is saved and destroyed. It is never a host and gets no credentials.
func TestDaemonBuildsAnImage(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		b := newBuilder(w)
		n, err := build(t, m, b)
		if err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		if got := imageIDs(*b.images); got != "ami-new ami-2 ami-base" {
			t.Errorf("images = %s", got)
		}
		if name := (*b.images)[0].Name; name != "kaji-go-amd64-"+n.CreatedAt.Format("20060102150405") {
			t.Errorf("name = %s", name)
		}
		if len(w.machines) != 0 || len(w.records) != 0 || len(w.hosts) != 0 || len(w.tokens) != 0 || len(w.deployKeys) != 0 {
			t.Errorf("left over: %v %v %v %v %v", w.machines, w.records, w.hosts, w.tokens, w.deployKeys)
		}
		tail := func(s string) string { return s[strings.LastIndex(strings.TrimSpace(s), "\n")+1:] }
		if len(w.scripts) != 4 || tail(w.scripts[2]) != "sudo flock /run/kaji-provision.lock env  bash \"$f\" install base go android </dev/null\n" || tail(w.scripts[3]) != "sudo bash \"$f\" seal kaji </dev/null\n" {
			t.Errorf("%d scripts", len(w.scripts))
		}
		if slices.Contains(w.events, protocol.HookCloudReady) {
			t.Errorf("events = %v", w.events)
		}
	})
}

func TestImageBuildProblems(t *testing.T) {
	t.Run("the account is still being checked", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			b := newBuilder(w)
			*b.refusal = notVerifiedError{errors.New("PendingVerification")}
			if _, err := build(t, m, b); err != nil {
				t.Fatal(err)
			}
			pass(time.Hour)
			n := onlyNode(t, m, protocol.CloudNodeCreating)
			if !strings.Contains(n.Detail, "still checking the account") || !w.records[n.ID].RequestedAt.IsZero() || w.creates < 10 || w.creates > 14 {
				t.Fatalf("%d requests, %+v", w.creates, n)
			}
			w.set(func() { *b.refusal = nil })
			pass(10 * time.Minute)
			if got := imageIDs(*b.images); got != "ami-new ami-2 ami-base" || len(w.records) != 0 {
				t.Fatalf("images = %s, nodes %v", got, w.records)
			}
		})
	})
	t.Run("the check does not end", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			b := newBuilder(w)
			*b.refusal = notVerifiedError{errors.New("PendingVerification")}
			if _, err := build(t, m, b); err != nil {
				t.Fatal(err)
			}
			pass(verifyLimit + time.Hour)
			if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, "PendingVerification") {
				t.Fatalf("%+v", n)
			}
		})
	})
	t.Run("the image is not saved", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			b := newBuilder(w)
			b.broken = true
			if _, err := build(t, m, b); err != nil {
				t.Fatal(err)
			}
			pass(time.Minute)
			n := onlyNode(t, m, protocol.CloudNodeFailed)
			if !strings.Contains(n.Error, "disk full") || len(w.machines) != 0 || imageIDs(*b.images) != "ami-2 ami-base ami-1" {
				t.Fatalf("%+v, images %s", n, imageIDs(*b.images))
			}
		})
	})
	t.Run("the disk is not clean", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			b := newBuilder(w)
			w.onRun = func(_ context.Context, script string) (string, error) {
				if strings.Contains(script, `"$f" seal`) {
					return "", errors.New("could hold credentials")
				}
				return "", nil
			}
			if _, err := build(t, m, b); err != nil {
				t.Fatal(err)
			}
			pass(time.Minute)
			if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, "could hold credentials") || len(w.machines) != 0 || *b.looks != 0 {
				t.Fatalf("%+v", n)
			}
		})
	})
	t.Run("a sealed machine is not asked again after a restart", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			b := newBuilder(w)
			n, err := build(t, m, b)
			if err != nil {
				t.Fatal(err)
			}
			// The machine needs a look more, so the daemon stops while it waits for that.
			for !w.records[n.ID].Sealed {
				pass(time.Millisecond)
			}
			m.Close()
			scripts := len(w.scripts)
			next := w.manager(t, m.o.Dir)
			defer next.Close()
			next.mu.Lock()
			next.o.Open = m.o.Open
			next.mu.Unlock()
			pass(time.Minute)
			if len(w.scripts) != scripts || imageIDs(*b.images) != "ami-new ami-2 ami-base" || len(w.records) != 0 {
				t.Fatalf("%d scripts after %d, images %s, nodes %v", len(w.scripts), scripts, imageIDs(*b.images), w.records)
			}
		})
	})
}

func TestImageBuildRequests(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		if _, err := build(t, m, newBuilder(w)); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			spec protocol.CloudNodeSpec
			err  string
		}{
			{protocol.CloudNodeSpec{Image: "java"}, "no image layer"},
			{protocol.CloudNodeSpec{}, "no image layer"},
			{protocol.CloudNodeSpec{Image: "go", Repo: "acme/app"}, "no repository"},
		} {
			tc.spec.Provider, tc.spec.BuildsImage = "aws", true
			if _, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: tc.spec}); err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%+v: %v", tc.spec, err)
			}
		}
		m.o.Open = func(string, map[string]string) (Provider, error) { return fakeProvider{w, "me"}, nil }
		if _, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", Image: "go", BuildsImage: true}}); err == nil || !strings.Contains(err.Error(), "build.sh") {
			t.Errorf("a provider without images: %v", err)
		}
	})
}

func TestAWSImages(t *testing.T) {
	fake := &fakeCloud{t: t}
	state, duplicate := "stopping", false
	fake.handle = func(action string, _ *http.Request, body string) (int, string) {
		switch action {
		case "DescribeInstances":
			return 200, `<DescribeInstancesResponse><reservationSet><item><instancesSet><item><instanceId>i-1</instanceId><instanceState><name>` + state + `</name></instanceState><tagSet><item><key>kaji-node</key><value>` + testNode + `</value></item></tagSet></item></instancesSet></item></reservationSet></DescribeInstancesResponse>`
		case "CreateImage":
			fake.has(body, "InstanceId=i-1", "Name=kaji-go-amd64-1", "ResourceType=image", "ResourceType=snapshot", "kaji-image")
			if duplicate {
				return 400, `<Response><Errors><Error><Code>InvalidAMIName.Duplicate</Code><Message>in use</Message></Error></Errors></Response>`
			}
			return 200, `<CreateImageResponse><imageId>ami-1</imageId></CreateImageResponse>`
		case "DescribeImages":
			image := func(id, tag, state, created string) string {
				return `<item><imageId>` + id + `</imageId><imageState>` + state + `</imageState><architecture>x86_64</architecture><creationDate>` + created + `</creationDate><tagSet><item><key>kaji-image</key><value>` + tag + `</value></item></tagSet></item>`
			}
			if strings.Contains(body, "kaji-go-amd64-1") {
				return 200, `<DescribeImagesResponse><imagesSet>` + image("ami-1", "kaji-go-amd64", "available", "2026-12-01T00:00:00.000Z") + `</imagesSet></DescribeImagesResponse>`
			}
			fake.has(body, "Owner.1=self", "tag-key")
			return 200, `<DescribeImagesResponse><imagesSet>` + image("ami-old", "kaji-go-amd64", "available", "2026-12-01T00:00:00.000Z") + image("ami-own", "my-cuda", "available", "2026-12-03T00:00:00.000Z") + image("ami-new", "kaji-base-amd64", "pending", "2026-12-02T00:00:00.000Z") + `</imagesSet></DescribeImagesResponse>`
		case "DeregisterImage":
			fake.has(body, "ImageId=ami-old", "DeleteAssociatedSnapshots=true")
			return 200, `<DeregisterImageResponse><return>true</return></DeregisterImageResponse>`
		case "DescribeVpcs":
			return 200, `<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-1</vpcId></item></vpcSet></DescribeVpcsResponse>`
		case "DescribeSecurityGroups":
			return 200, `<DescribeSecurityGroupsResponse><securityGroupInfo><item><groupId>sg-1</groupId></item></securityGroupInfo></DescribeSecurityGroupsResponse>`
		case "AuthorizeSecurityGroupIngress":
			return 200, `<AuthorizeSecurityGroupIngressResponse/>`
		case "RunInstances":
			return 400, `<Response><Errors><Error><Code>PendingVerification</Code><Message>being validated</Message></Error></Errors></Response>`
		}
		return fake.unexpected(action, body)
	}
	a := awsCloud{aws.Config{Credentials: credentials.NewStaticCredentialsProvider("id", "secret", ""), HTTPClient: &http.Client{Transport: fake}}}
	r := Request{NodeID: testNode, Spec: protocol.CloudNodeSpec{Region: "ap-northeast-1", Image: "go", InstanceType: "m7i.xlarge"}, Arch: amd64}
	create := func(want string) {
		t.Helper()
		if id, err := a.CreateImage(t.Context(), r, "kaji-go-amd64", "kaji-go-amd64-1"); err != nil || id != want {
			t.Errorf("%s: %q, %v", state, id, err)
		}
	}
	create("")
	state = "stopped"
	create("ami-1")
	duplicate = true
	create("ami-1")
	state = "shutting-down"
	if _, err := a.CreateImage(t.Context(), r, "kaji-go-amd64", "kaji-go-amd64-1"); err == nil {
		t.Error("a machine that goes away gave an image")
	}
	images, err := a.Images(t.Context(), "ap-northeast-1")
	if err != nil || imageIDs(images) != "ami-new ami-old" || images[0].State != protocol.CloudImagePending || images[1].State != protocol.CloudImageReady || images[1].Layer != "go" || images[1].Arch != amd64 {
		t.Errorf("%+v, %v", images, err)
	}
	if err := a.RemoveImage(t.Context(), "ap-northeast-1", "ami-old"); err != nil {
		t.Error(err)
	}
	if err := a.Create(t.Context(), r); !errors.As(err, new(notVerifiedError)) {
		t.Errorf("a new account: %v", err)
	}
}
