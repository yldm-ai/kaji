//go:build !js

package cloud

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v9"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armdeployments/v3"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resources/armresources/v4"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	azureDeployment = "kaji"
	// azureMachine is the name of the machine in azure_template.json.
	azureMachine = "kaji"
	// azureZones are the names of the zones in every region that has some.
	azureZones  = "1 2 3"
	azurePrices = "https://prices.azure.com/api/retail/prices"
)

// azureTemplate describes the machine with the network it needs; ARM creates and repeats it as one unit.
//
//go:embed azure_template.json
var azureTemplate []byte

// azureCloud keeps each node in a resource group of its own, so that deleting the group leaves nothing behind that costs money.
type azureCloud struct {
	hc          *http.Client
	groups      *armresources.ResourceGroupsClient
	deployments *armdeployments.DeploymentsClient
	machines    *armcompute.VirtualMachinesClient
}

func newAzure(c map[string]string, hc *http.Client) (Provider, error) {
	options := azcore.ClientOptions{Transport: hc}
	credential, err := azidentity.NewClientSecretCredential(c["tenantId"], c["clientId"], c["clientSecret"], &azidentity.ClientSecretCredentialOptions{ClientOptions: options})
	if err != nil {
		return nil, err
	}
	groups, err := armresources.NewResourceGroupsClient(c["subscriptionId"], credential, &arm.ClientOptions{ClientOptions: options})
	if err != nil {
		return nil, err
	}
	deployments, err := armdeployments.NewDeploymentsClient(c["subscriptionId"], credential, &arm.ClientOptions{ClientOptions: options})
	if err != nil {
		return nil, err
	}
	machines, err := armcompute.NewVirtualMachinesClient(c["subscriptionId"], credential, &arm.ClientOptions{ClientOptions: options})
	if err != nil {
		return nil, err
	}
	return azureCloud{hc, groups, deployments, machines}, nil
}

// parseAzureSizeFeatures matches ^Standard_[A-Z]+[0-9]+(?:-[0-9]+)?([a-z]*)(?:_|$)
// and returns the feature letters (e.g. "p" for Arm).
func parseAzureSizeFeatures(s string) (string, bool) {
	rest, ok := strings.CutPrefix(s, "Standard_")
	if !ok {
		return "", false
	}
	i := 0
	for i < len(rest) && rest[i] >= 'A' && rest[i] <= 'Z' {
		i++
	}
	if i == 0 {
		return "", false
	}
	dStart := i
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == dStart {
		return "", false
	}
	if i < len(rest) && rest[i] == '-' {
		i++
		cStart := i
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == cStart {
			return "", false
		}
	}
	fStart := i
	for i < len(rest) && rest[i] >= 'a' && rest[i] <= 'z' {
		i++
	}
	if i < len(rest) && rest[i] != '_' {
		return "", false
	}
	return rest[fStart:i], true
}

func (a azureCloud) Offer(ctx context.Context, s protocol.CloudNodeSpec) (Offer, error) {
	if s.Subnet != "" || s.SecurityGroup != "" {
		return Offer{}, errors.New("an Azure node gets a network of its own; leave out the subnet and the security group")
	}
	features, ok := parseAzureSizeFeatures(s.InstanceType)
	if !ok {
		return Offer{}, fmt.Errorf("%q is not an Azure machine size such as Standard_D2s_v5", s.InstanceType)
	}
	// Prices need no account, so this is what finds out now that the credentials do not work.
	if _, err := a.groups.CheckExistence(ctx, "kaji-nodes", nil); err != nil {
		return Offer{}, err
	}
	// The size that is paid for anyway.
	s.DiskGB = protocol.CloudBilledDiskGB("azure", s.DiskGB)
	o := Offer{Spec: s, Arch: amd64, Image: "server", Price: a.price(ctx, s)}
	if s.Zone == "" {
		o.Zones = azureZones
	}
	if strings.IndexByte(features, 'p') >= 0 {
		o.Arch, o.Image = arm64, "server-arm64"
	}
	return o, nil
}

func (a azureCloud) price(ctx context.Context, s protocol.CloudNodeSpec) protocol.CloudPrice {
	filter := fmt.Sprintf("serviceName eq 'Virtual Machines' and armRegionName eq '%s' and armSkuName eq '%s' and priceType eq 'Consumption'", s.Region, s.InstanceType)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, azurePrices+"?$filter="+url.QueryEscape(filter), nil)
	if err != nil {
		return unknownPrice("the Azure price list could not be read", err)
	}
	resp, err := a.hc.Do(req)
	if err != nil {
		return unknownPrice("the Azure price list could not be read", err)
	}
	defer resp.Body.Close()
	var list struct {
		Items []struct {
			CurrencyCode, UnitOfMeasure, ProductName, SkuName string
			RetailPrice                                       float64
		}
	}
	if resp.StatusCode != http.StatusOK {
		return unknownPrice("the Azure price list could not be read", errors.New(resp.Status))
	}
	if err := jsonv2.UnmarshalRead(resp.Body, &list, cloudJSONUnmarshalOpts); err != nil {
		return unknownPrice("the Azure price list could not be read", err)
	}
	for _, i := range list.Items {
		if i.UnitOfMeasure == "1 Hour" && i.RetailPrice > 0 && !strings.Contains(i.ProductName, "Windows") && !strings.Contains(i.ProductName, "Cloud Services") && !strings.Contains(i.SkuName, "Spot") && !strings.Contains(i.SkuName, "Low Priority") {
			return protocol.CloudPrice{Known: true, Hourly: i.RetailPrice, Currency: i.CurrencyCode, Note: "pay-as-you-go machine; disk, public address and traffic cost extra"}
		}
	}
	return unknownPrice("the Azure price list has no pay-as-you-go price for this size in this region", nil)
}

func (a azureCloud) Create(ctx context.Context, r Request) error {
	tags := map[string]*string{nodeTag: &r.NodeID}
	if _, err := a.groups.CreateOrUpdate(ctx, r.resourceName(), armresources.ResourceGroup{Location: &r.Spec.Region, Tags: tags}, nil); err != nil {
		return err
	}
	var template map[string]any
	if err := jsonv2.Unmarshal(azureTemplate, &template, cloudJSONUnmarshalOpts); err != nil {
		return err
	}
	zones := []string{}
	if r.Spec.Zone != "" {
		zones = append(zones, r.Spec.Zone)
	}
	parameters := map[string]*armdeployments.DeploymentParameter{}
	for name, v := range map[string]any{
		"size": r.Spec.InstanceType, "sku": r.Image, "zones": zones, "diskGB": r.Spec.DiskGB, "publicKey": r.PublicKey,
		"userData": base64.StdEncoding.EncodeToString([]byte(r.UserData)), "tags": map[string]string{nodeTag: r.NodeID, "Name": cmp.Or(r.Spec.Name, r.resourceName())},
	} {
		parameters[name] = &armdeployments.DeploymentParameter{Value: v}
	}
	mode := armdeployments.DeploymentModeIncremental
	_, err := a.deployments.BeginCreateOrUpdate(ctx, r.resourceName(), azureDeployment, armdeployments.Deployment{
		Properties: &armdeployments.DeploymentProperties{Mode: &mode, Template: template, Parameters: parameters},
	}, nil)
	var api *azcore.ResponseError
	if errors.As(err, &api) && api.ErrorCode == "DeploymentActive" {
		return nil // an earlier attempt is still running
	}
	if err != nil && azureFull(err.Error()) {
		return noCapacityError{refused(err)}
	}
	return err
}

// azureFull reports whether an error of Azure, whose code can be deep inside, says that the zone or region has no such machine now. A zone that the region does not have counts too, so that the attempt goes on to its end. A used up quota does not: it holds for all zones.
func azureFull(text string) bool {
	for _, code := range []string{"SkuNotAvailable", "AllocationFailed", "OverconstrainedZonalAllocationRequest", "OverconstrainedAllocationRequest", "AvailabilityZoneNotSupported", "LocationNotSupportAvailabilityZones", "InvalidAvailabilityZone"} {
		if strings.Contains(text, code) {
			return true
		}
	}
	return false
}

func azureNotFound(err error) bool {
	var api *azcore.ResponseError
	return errors.As(err, &api) && api.StatusCode == http.StatusNotFound
}

// group returns the state of the node's resource group, or "" when there is none.
func (a azureCloud) group(ctx context.Context, r Request) (string, error) {
	g, err := a.groups.Get(ctx, r.resourceName(), nil)
	if azureNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if value(g.Tags[nodeTag]) != r.NodeID {
		return "", fmt.Errorf("resource group %s does not carry the tag %s=%s", r.resourceName(), nodeTag, r.NodeID)
	}
	if g.Properties == nil {
		return "Unknown", nil
	}
	return cmp.Or(value(g.Properties.ProvisioningState), "Unknown"), nil
}

func (a azureCloud) Find(ctx context.Context, r Request) (*Machine, error) {
	state, err := a.group(ctx, r)
	if err != nil || state == "" {
		return nil, err
	}
	if state == "Deleting" {
		return &Machine{}, nil
	}
	d, err := a.deployments.Get(ctx, r.resourceName(), azureDeployment, nil)
	if azureNotFound(err) {
		return nil, nil // the group alone: Create did not get further
	}
	if err != nil {
		return nil, err
	}
	m := &Machine{}
	if d.Properties == nil {
		return m, nil
	}
	switch value(d.Properties.ProvisioningState) {
	case armdeployments.ProvisioningStateFailed, armdeployments.ProvisioningStateCanceled:
		m.Failure = "the Azure deployment failed" + azureReason(d.Properties.Error)
		m.Full = azureErrorFull(d.Properties.Error)
	case armdeployments.ProvisioningStateSucceeded:
		power, err := a.power(ctx, r)
		if azureNotFound(err) {
			return nil, nil // it was deleted outside Kaji, and Destroy removes the rest of the group
		}
		if err != nil {
			return nil, err
		}
		if m.Stopped = power == "deallocating" || power == "deallocated"; m.Stopped {
			return m, nil
		}
		if outputs, ok := d.Properties.Outputs.(map[string]any); ok {
			if address, ok := outputs["address"].(map[string]any); ok {
				m.Address, _ = address["value"].(string)
			}
		}
	}
	return m, nil
}

func azureErrorFull(e *armdeployments.ErrorResponse) bool {
	return e != nil && (azureFull(value(e.Code)) || azureFull(value(e.Message)) || slices.ContainsFunc(e.Details, azureErrorFull))
}

// azureReason finds the innermost error; the outer ones say only that a deployment failed.
func azureReason(e *armdeployments.ErrorResponse) string {
	if e == nil {
		return ""
	}
	for len(e.Details) > 0 && e.Details[0] != nil {
		e = e.Details[0]
	}
	return ": " + cmp.Or(value(e.Message), value(e.Code))
}

func (a azureCloud) Destroy(ctx context.Context, r Request) error {
	state, err := a.group(ctx, r)
	if err != nil || state == "" || state == "Deleting" {
		return err
	}
	_, err = a.groups.BeginDelete(ctx, r.resourceName(), nil)
	if azureNotFound(err) {
		return nil
	}
	return err
}

// power returns the state of the machine, such as running or deallocated. One that was only shut down is "stopped" and costs as much as a running one.
func (a azureCloud) power(ctx context.Context, r Request) (string, error) {
	view, err := a.machines.InstanceView(ctx, r.resourceName(), azureMachine, nil)
	if err != nil {
		return "", err
	}
	for _, s := range view.Statuses {
		if s == nil {
			continue
		}
		if state, ok := strings.CutPrefix(value(s.Code), "PowerState/"); ok {
			return state, nil
		}
	}
	return "", nil
}

// Stop gives the machine back, which is what ends its price, and does not wait for it. Its disk and address stay.
func (a azureCloud) Stop(ctx context.Context, r Request) error {
	m, err := a.Find(ctx, r)
	if err != nil || m == nil || m.Stopped {
		return err
	}
	_, err = a.machines.BeginDeallocate(ctx, r.resourceName(), azureMachine, nil)
	return err
}

// Start waits for the end, since only that tells whether Azure has a machine.
func (a azureCloud) Start(ctx context.Context, r Request) error {
	m, err := a.Find(ctx, r)
	if err != nil || m == nil || !m.Stopped {
		return err
	}
	start, err := a.machines.BeginStart(ctx, r.resourceName(), azureMachine, nil)
	if err != nil {
		return err
	}
	_, err = start.PollUntilDone(ctx, &runtime.PollUntilDoneOptions{Frequency: 5 * time.Second})
	return err
}
