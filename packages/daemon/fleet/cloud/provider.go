//go:build !js

// Package cloud creates machines in public clouds that run a kaji daemon and join the connected hosts, and destroys them when they are idle.
package cloud

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// nodeTag marks every resource of a node with its ID. A provider looks machines up by it and never touches one without it.
const nodeTag = "kaji-node"

// Request is one machine as a provider sees it. Repeating it unchanged must not create a second machine.
type Request struct {
	NodeID string
	Spec   protocol.CloudNodeSpec
	Arch   string
	Image  string
	// UserData is the cloud-init document, PublicKey the SSH key in it.
	UserData  string
	PublicKey string
}

// resourceName is the name of a node's resources; every provider accepts lower case letters, digits and dashes.
func (r Request) resourceName() string { return "kaji-node-" + r.NodeID }

// Offer is what a provider asks for a machine, with the choices it made for fields the user left empty.
type Offer struct {
	Spec  protocol.CloudNodeSpec
	Arch  string // amd64 or arm64
	Image string
	Price protocol.CloudPrice
	// Zones lists, separated by spaces, the zones of the region to try when Spec.Zone, or the one that the provider takes without it, has no machine left. It is empty when the user chose the zone.
	Zones string
}

// noCapacityError is a refusal because the zone has no machine left. The provider keeps nothing of the request.
type noCapacityError struct{ error }

// notStartedError is a machine that was made and did not start in time or stopped again, while others of its kind do.
type notStartedError struct{ error }

// stuckError is a machine that runs and did not get its tools because it, its network or the way to it hangs, which says nothing about the next one.
type stuckError struct{ error }

// typeRefusedError is a refusal of the machine type for this account, which holds in every zone, while another type may be allowed.
type typeRefusedError struct{ error }

// Machine is a machine that exists at a provider.
type Machine struct {
	// Address is the public address, empty until there is one.
	Address string
	// Failure is why the provider gave up on the machine. Full means that its zone had none left.
	Failure string
	Full    bool
	// Stopped reports that the machine is off or going off, and costs only what CloudPool.StoppedHourly counts.
	Stopped bool
}

// Provider is one cloud with the credentials of one account.
type Provider interface {
	// Offer resolves and prices a machine; it creates nothing. A price it cannot find out is part of the offer, not an error.
	Offer(ctx context.Context, spec protocol.CloudNodeSpec) (Offer, error)
	// Create requests the machine and is safe to repeat.
	Create(ctx context.Context, r Request) error
	// Find returns the machine, or nil when the provider lists none.
	Find(ctx context.Context, r Request) (*Machine, error)
	// Destroy deletes the machine and everything created for it alone; it succeeds when nothing is left to delete.
	Destroy(ctx context.Context, r Request) error
}

// Pauser is a provider whose machines can be stopped, so that they keep their disk and cost little else. The pool needs it to hold its budget without losing work.
type Pauser interface {
	Stop(ctx context.Context, r Request) error
	Start(ctx context.Context, r Request) error
}

// Identifier is a provider that can tell which account its credentials belong to.
type Identifier interface {
	AccountID(ctx context.Context) (string, error)
}

// wrongAccountError says that credentials work, but belong to another account than the configured one.
type wrongAccountError struct{ error }

// checkAccount refuses credentials of another account than the configured one. It is not asked before a machine is destroyed, which has to work whatever the configuration says.
func (e catalogEntry) checkAccount(ctx context.Context, p Provider, c protocol.CloudProviderConfig) error {
	if c.AccountID == "" {
		return nil
	}
	i, ok := p.(Identifier)
	if !ok {
		return fmt.Errorf("%s cannot tell which account its credentials belong to", e.Name)
	}
	got, err := i.AccountID(ctx)
	if err != nil {
		return fmt.Errorf("find out which account the credentials for %s belong to: %w", e.title(), err)
	}
	if got != c.AccountID {
		return wrongAccountError{fmt.Errorf("the credentials for %s belong to account %s, but %s.account_id is %s; sign in with a key of that account: kaji cloud login %s", e.title(), got, protocol.CloudConfigPath(e.ID, e.Account), c.AccountID, e.Ref())}
	}
	return nil
}

// Opener connects to a provider with an account's credentials.
type Opener func(provider string, credentials map[string]string) (Provider, error)

const (
	arm64 = "arm64"
	amd64 = "amd64"
)

// gcpAllowedTypes may be created at Google Cloud unless the configuration names others.
var gcpAllowedTypes = []string{"e2-small", "e2-medium", "e2-standard-2", "e2-standard-4", "e2-standard-8", "n2-standard-2", "n2-standard-4"}

type catalogEntry struct {
	protocol.CloudProvider
	open func(credentials map[string]string, hc *http.Client) (Provider, error)
	// tools is whether a node gets the tools of an image layer by default, from an image or by installing them. Without them no agent works there, so every provider of the pool has it.
	tools bool
}

var catalog = []catalogEntry{
	{open: newAWS, tools: true, CloudProvider: protocol.CloudProvider{ID: "aws", Name: "AWS", Region: protocol.DefaultAWSRegion, InstanceType: protocol.DefaultAWSInstanceType, Fields: []protocol.CloudCredentialField{
		{Name: "accessKeyId", Label: "Access key ID", Env: "AWS_ACCESS_KEY_ID"},
		{Name: "secretAccessKey", Label: "Secret access key", Env: "AWS_SECRET_ACCESS_KEY"},
	}}},
	{open: newGCP, tools: true, CloudProvider: protocol.CloudProvider{ID: "gcp", Name: "Google Cloud", Region: protocol.DefaultGCPRegion, InstanceType: protocol.DefaultGCPInstanceType, AllowedTypes: gcpAllowedTypes, Fields: []protocol.CloudCredentialField{
		{Name: "serviceAccount", Label: "Service account key (JSON)", Env: "GOOGLE_CREDENTIALS"},
	}}},
	{open: newAzure, tools: true, CloudProvider: protocol.CloudProvider{ID: "azure", Name: "Azure", Region: protocol.DefaultAzureRegion, InstanceType: protocol.DefaultAzureInstanceType, Fields: []protocol.CloudCredentialField{
		{Name: "tenantId", Label: "Tenant ID", Env: "AZURE_TENANT_ID"},
		{Name: "clientId", Label: "Client ID", Env: "AZURE_CLIENT_ID"},
		{Name: "clientSecret", Label: "Client secret", Env: "AZURE_CLIENT_SECRET"},
		{Name: "subscriptionId", Label: "Subscription ID", Env: "AZURE_SUBSCRIPTION_ID"},
	}}},
	{open: newAliyun, CloudProvider: protocol.CloudProvider{ID: "aliyun", Name: "Alibaba Cloud", Region: "cn-hangzhou", InstanceType: "ecs.g7.xlarge", Requires: []string{"subnet", "securityGroup"}, Fields: []protocol.CloudCredentialField{
		{Name: "accessKeyId", Label: "AccessKey ID", Env: "ALIBABA_CLOUD_ACCESS_KEY_ID"},
		{Name: "accessKeySecret", Label: "AccessKey secret", Env: "ALIBABA_CLOUD_ACCESS_KEY_SECRET"},
	}}},
	{open: newTencent, CloudProvider: protocol.CloudProvider{ID: "tencent", Name: "Tencent Cloud", Region: "ap-guangzhou", InstanceType: "S5.LARGE16", Requires: []string{"securityGroup"}, Fields: []protocol.CloudCredentialField{
		{Name: "secretId", Label: "SecretId", Env: "TENCENTCLOUD_SECRET_ID"},
		{Name: "secretKey", Label: "SecretKey", Env: "TENCENTCLOUD_SECRET_KEY"},
	}}},
	{open: newVolcengine, CloudProvider: protocol.CloudProvider{ID: "volcengine", Name: "Volcengine", Region: "cn-beijing", InstanceType: "ecs.g3i.xlarge", Requires: []string{"subnet", "securityGroup"}, Fields: []protocol.CloudCredentialField{
		{Name: "accessKeyId", Label: "Access key ID", Env: "VOLCENGINE_ACCESS_KEY"},
		{Name: "secretAccessKey", Label: "Secret access key", Env: "VOLCENGINE_SECRET_KEY"},
	}}},
}

var (
	catalogByID = func() map[string]catalogEntry {
		m := make(map[string]catalogEntry, len(catalog))
		for _, e := range catalog {
			m[e.ID] = e
		}
		return m
	}()
	catalogIDs = func() string {
		ids := make([]string, len(catalog))
		for i, e := range catalog {
			ids[i] = e.ID
		}
		return strings.Join(ids, ", ")
	}()
)

func lookup(provider string) (catalogEntry, error) {
	if e, ok := catalogByID[provider]; ok {
		return e, nil
	}
	return catalogEntry{}, fmt.Errorf("unknown cloud provider %q; choose one of %s", provider, catalogIDs)
}

// Open connects to a provider's real API.
func Open(provider string, credentials map[string]string) (Provider, error) {
	e, err := lookup(provider)
	if err != nil {
		return nil, err
	}
	return e.open(credentials, &http.Client{Timeout: time.Minute})
}

// checkCredentials keeps the known fields and reports missing ones.
func (e catalogEntry) checkCredentials(in map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(e.Fields))
	for _, f := range e.Fields {
		v := strings.TrimSpace(in[f.Name])
		if v == "" {
			return nil, fmt.Errorf("%s needs %s (%s)", e.Name, f.Label, f.Name)
		}
		out[f.Name] = v
	}
	if len(in) > len(out) {
		for name := range in {
			if _, ok := out[name]; !ok {
				return nil, fmt.Errorf("%s has no credential field %q", e.Name, name)
			}
		}
	}
	return out, nil
}

const (
	defaultDiskGB      = protocol.DefaultCloudDiskGB
	minDiskGB          = 20
	maxDiskGB          = 2000
	defaultIdleMinutes = 30
	minIdleMinutes     = 5
)

func validSpecToken(v string) bool {
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '/' {
			continue
		}
		return false
	}
	return true
}

// complete fills a spec with the provider's defaults and checks what does not depend on the provider's answers.
func (e catalogEntry) complete(s protocol.CloudNodeSpec) (protocol.CloudNodeSpec, error) {
	if s.Region == "" {
		s.Region = e.Region
	}
	if s.InstanceType == "" {
		s.InstanceType = e.InstanceType
	}
	// Region and names become part of host names, URLs and filters.
	if !validSpecToken(s.Region) {
		return s, fmt.Errorf("invalid region %q", s.Region)
	}
	if !validSpecToken(s.Zone) {
		return s, fmt.Errorf("invalid zone %q", s.Zone)
	}
	if !validSpecToken(s.InstanceType) {
		return s, fmt.Errorf("invalid instance type %q", s.InstanceType)
	}
	if !validSpecToken(s.Subnet) {
		return s, fmt.Errorf("invalid subnet %q", s.Subnet)
	}
	if !validSpecToken(s.Image) {
		return s, fmt.Errorf("invalid image %q", s.Image)
	}
	if !validSpecToken(s.SecurityGroup) {
		return s, fmt.Errorf("invalid security group %q", s.SecurityGroup)
	}
	if strings.IndexByte(s.Region, '/') >= 0 || strings.IndexByte(s.Zone, '/') >= 0 || strings.IndexByte(s.InstanceType, '/') >= 0 || strings.IndexByte(s.Region, '.') >= 0 {
		return s, errors.New("invalid region, zone or instance type")
	}
	switch {
	case s.DiskGB == 0:
		s.DiskGB = defaultDiskGB
	case s.DiskGB < minDiskGB || s.DiskGB > maxDiskGB:
		return s, fmt.Errorf("the disk must have %d to %d GB", minDiskGB, maxDiskGB)
	}
	switch {
	case s.IdleMinutes == 0:
		s.IdleMinutes = defaultIdleMinutes
	case s.IdleMinutes != protocol.CloudIdleNever && s.IdleMinutes < minIdleMinutes:
		return s, fmt.Errorf("the idle time must be at least %d minutes", minIdleMinutes)
	}
	if slices.Contains(e.Requires, "subnet") && s.Subnet == "" {
		return s, fmt.Errorf("%s needs a subnet of your account; its machines get a public address", e.Name)
	}
	if slices.Contains(e.Requires, "securityGroup") && s.SecurityGroup == "" {
		return s, fmt.Errorf("%s needs a security group of your account that allows TCP port 22 from this machine", e.Name)
	}
	return s, nil
}

func unknownPrice(reason string, err error) protocol.CloudPrice {
	if err != nil {
		reason += ": " + err.Error()
	}
	return protocol.CloudPrice{Note: reason}
}

// ubuntuArch maps the architecture names providers use.
func ubuntuArch(name string) string {
	if strings.EqualFold(name, "arm64") || strings.EqualFold(name, "arm") || strings.EqualFold(name, "aarch64") {
		return arm64
	}
	return amd64
}
