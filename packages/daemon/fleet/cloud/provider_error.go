//go:build !js

package cloud

import (
	"errors"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/alibabacloud-go/tea/tea"
	"github.com/aws/smithy-go"
	jsonv2 "github.com/go-json-experiment/json"
	tencent "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
	"github.com/volcengine/volcengine-go-sdk/volcengine/volcengineerr"
)

// refusedError is an error of a provider in the words that help a user: what it refused and why. The text of the SDKs has the whole HTTP answer or a thousand characters of ciphertext beside it. The error itself stays reachable for those who look at its code.
type refusedError struct {
	err  error
	text string
}

func (r refusedError) Error() string { return r.text }
func (r refusedError) Unwrap() error { return r.err }

// refused words an error of a provider whose SDK gives more than a sentence; every other error stays as it is.
func refused(err error) error {
	if err == nil {
		return nil
	}
	code, message := "", ""
	if api, ok := errors.AsType[*azcore.ResponseError](err); ok {
		code, message = azureRefusal(api)
	} else if auth, ok := errors.AsType[*azidentity.AuthenticationFailedError](err); ok {
		code, message = azureSignInRefusal(auth)
	} else if api, ok := errors.AsType[*tea.SDKError](err); ok {
		code, message = tea.StringValue(api.Code), tea.StringValue(api.Message)
		// "code: 404, Specified access key is not found. request id: 01A2"
		message, _, _ = strings.Cut(message, " request id: ")
		if status, rest, ok := strings.Cut(message, ", "); ok && strings.HasPrefix(status, "code: ") {
			message = rest
		}
	} else if api, ok := errors.AsType[*tencent.TencentCloudSDKError](err); ok {
		code, message = api.Code, api.Message
	} else if api, ok := errors.AsType[volcengineerr.RequestFailure](err); ok {
		code, message = api.Code(), api.Message()
	} else if api, ok := errors.AsType[smithy.APIError](err); ok {
		code, message = api.ErrorCode(), api.ErrorMessage()
		// Only `aws sts decode-authorization-message` reads what follows, and it says no more than the sentence before it.
		message, _, _ = strings.Cut(message, "Encoded authorization failure message:")
	}
	message = strings.Join(strings.Fields(message), " ")
	switch {
	case message == "":
		return err
	case code != "":
		message += " (" + code + ")"
	}
	return refusedError{err, message}
}

// azureDetail is an error in an answer of Azure. A deployment says only that it failed, and the reason is in the innermost detail.
type azureDetail struct {
	Code    string        `json:"code"`
	Message string        `json:"message"`
	Details []azureDetail `json:"details"`
}

func azureRefusal(api *azcore.ResponseError) (code, message string) {
	if api.RawResponse == nil || api.RawResponse.Body == nil {
		return "", ""
	}
	// It keeps the answer readable for the text of the error itself.
	body, err := runtime.Payload(api.RawResponse)
	var answer struct {
		Error azureDetail `json:"error"`
	}
	if err != nil || jsonv2.Unmarshal(body, &answer, cloudJSONUnmarshalOpts) != nil {
		return "", ""
	}
	d := answer.Error
	for len(d.Details) > 0 && d.Details[0].Message != "" {
		d = d.Details[0]
	}
	return d.Code, d.Message
}

// azureSignInRefusal words why Azure does not take the credentials. Its sign-in answers in another form than the rest of Azure.
func azureSignInRefusal(auth *azidentity.AuthenticationFailedError) (code, message string) {
	if auth.RawResponse == nil || auth.RawResponse.Body == nil {
		return "", ""
	}
	body, err := runtime.Payload(auth.RawResponse)
	var answer struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	if err != nil || jsonv2.Unmarshal(body, &answer, cloudJSONUnmarshalOpts) != nil {
		return "", ""
	}
	// What follows is for the support of Microsoft.
	message, _, _ = strings.Cut(answer.Description, "Trace ID:")
	return answer.Error, message
}
