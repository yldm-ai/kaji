//go:build !js

package cloud

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/alibabacloud-go/tea/tea"
	"github.com/aws/smithy-go"
	tencent "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
	"github.com/volcengine/volcengine-go-sdk/volcengine/volcengineerr"
)

func TestARefusalSaysOnlyWhatWasRefused(t *testing.T) {
	azure := func(body string) error {
		return runtime.NewResponseError(&http.Response{
			Status: "400 Bad Request", StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(body)),
			Request: &http.Request{Method: http.MethodPut, URL: &url.URL{Scheme: "https", Host: "management.azure.com", Path: "/subscriptions/s/deployments/kaji"}},
		})
	}
	plain := errors.New("Quota 'CPUS_ALL_REGIONS' exceeded.  Limit: 32.0 globally.")
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"aws": {
			fmt.Errorf("operation error EC2: RunInstances, https response error StatusCode: 403, RequestID: 1, %w", &smithy.GenericAPIError{Code: "UnauthorizedOperation", Message: "User kaji-cloud is not authorized to perform: ec2:RunInstances. Encoded authorization failure message: " + strings.Repeat("x", 900)}),
			"User kaji-cloud is not authorized to perform: ec2:RunInstances. (UnauthorizedOperation)",
		},
		"azure deployment": {
			azure(`{"error":{"code":"InvalidTemplateDeployment","message":"The template deployment 'kaji' is not valid.","details":[{"code":"SkuNotAvailable","message":"Standard_D8s_v5 is currently not available in\n location 'eastus'."}]}}`),
			"Standard_D8s_v5 is currently not available in location 'eastus'. (SkuNotAvailable)",
		},
		"azure": {azure(`{"error":{"code":"AuthorizationFailed","message":"The client has no authorization."}}`), "The client has no authorization. (AuthorizationFailed)"},
		"azure sign-in": {
			&azidentity.AuthenticationFailedError{RawResponse: &http.Response{
				Status: "400 Bad Request", StatusCode: http.StatusBadRequest,
				Body:    io.NopCloser(strings.NewReader(`{"error":"invalid_tenant","error_description":"AADSTS90002: Tenant 't' not found. Trace ID: 1 Correlation ID: 2 Timestamp: 2027-01-02 01:19:15Z","error_codes":[90002]}`)),
				Request: &http.Request{Method: http.MethodGet, URL: &url.URL{Scheme: "https", Host: "login.microsoftonline.com"}},
			}},
			"AADSTS90002: Tenant 't' not found. (invalid_tenant)",
		},
		"alibaba cloud": {
			tea.NewSDKError(map[string]any{"code": "InvalidAccessKeyId.NotFound", "statusCode": 404, "message": "code: 404, Specified access key is not found. request id: 01A2", "data": map[string]any{"HostId": "ecs"}}),
			"Specified access key is not found. (InvalidAccessKeyId.NotFound)",
		},
		"tencent cloud": {
			tencent.NewTencentCloudSDKError("AuthFailure.SecretIdNotFound", "The SecretId is not found.", "1"),
			"The SecretId is not found. (AuthFailure.SecretIdNotFound)",
		},
		"volcengine": {
			volcengineerr.NewRequestFailure(volcengineerr.New("InvalidAccessKey", "The security token is invalid.", nil), http.StatusUnauthorized, "1"),
			"The security token is invalid. (InvalidAccessKey)",
		},
		"volcengine out of reach": {
			volcengineerr.New("RequestError", "send request failed", errors.New("no route")),
			volcengineerr.New("RequestError", "send request failed", errors.New("no route")).Error(),
		},
		"other provider": {plain, plain.Error()},
		"no sentence":    {&smithy.GenericAPIError{Code: "Throttled"}, "api error Throttled: "},
	} {
		got := refused(tc.err)
		if got.Error() != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		if !errors.Is(got, tc.err) {
			t.Errorf("%s: the error of the provider is out of reach", name)
		}
	}
	if refused(nil) != nil {
		t.Error("nothing was refused")
	}
	full := azure(`{"error":{"code":"SkuNotAvailable","message":"full"}}`)
	if api := new(azcore.ResponseError); !errors.As(refused(full), &api) || !azureFull(api.Error()) {
		t.Errorf("%v hides the answer of Azure", refused(full))
	}
	// An answer that is not the one of Azure, such as that of a proxy, keeps its text.
	if err := azure("<html>bad gateway</html>"); refused(err).Error() != err.Error() || !strings.Contains(err.Error(), "bad gateway") {
		t.Errorf("a proxy's answer reads %q", refused(err))
	}
}
