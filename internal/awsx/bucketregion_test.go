package awsx

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

type fakeHead struct {
	out *s3.HeadBucketOutput
	err error
}

func (f fakeHead) HeadBucket(context.Context, *s3.HeadBucketInput, ...func(*s3.Options)) (*s3.HeadBucketOutput, error) {
	return f.out, f.err
}

func httpErr(status int, region string) error {
	h := http.Header{}
	if region != "" {
		h.Set("X-Amz-Bucket-Region", region)
	}
	return &awshttp.ResponseError{ResponseError: &smithyhttp.ResponseError{
		Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status, Header: h}},
		Err:      errors.New(http.StatusText(status)),
	}}
}

// The region comes from HeadBucket whether or not the call is allowed
// (fix-ai-guard-start D1): a refused call (403) at us-east-1 for a bucket in
// ap-northeast-1 names the region, as observed on 2026-12-03.
func TestBucketRegion(t *testing.T) {
	for name, tc := range map[string]struct {
		api  fakeHead
		want string
		err  string
	}{
		"allowed":            {api: fakeHead{out: &s3.HeadBucketOutput{BucketRegion: aws.String("eu-west-2")}}, want: "eu-west-2"},
		"allowed, no header": {api: fakeHead{out: &s3.HeadBucketOutput{}}, want: "us-east-1"},
		"refused":            {api: fakeHead{err: httpErr(403, "ap-northeast-1")}, want: "ap-northeast-1"},
		"redirect":           {api: fakeHead{err: httpErr(301, "eu-central-1")}, want: "eu-central-1"},
		"missing":            {api: fakeHead{err: httpErr(404, "")}, err: "bucket b doesn't exist"},
		"no response":        {api: fakeHead{err: errors.New("dial tcp: timeout")}, err: "find the region of bucket b: dial tcp: timeout"},
	} {
		got, err := BucketRegion(context.Background(), tc.api, "b")
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: err %v, want %q", name, err, tc.err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: %q, %v; want %q", name, got, err, tc.want)
		}
	}
}
