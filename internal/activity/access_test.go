package activity

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// sdkDenied is an S3 GetObject refusal as the AWS SDK words it, from a real
// alert with the account ids, names, and request ids replaced.
func sdkDenied(key, action, resource, reason string) error {
	return fmt.Errorf("read %s: %w", key, fmt.Errorf(`operation error S3: GetObject, https response error StatusCode: 403, RequestID: REQ1, HostID: HOST1, api error AccessDenied: User: arn:aws:sts::111122223333:assumed-role/guardrail-msp_a-GuardRole-ABC/guardrail-msp_a is not authorized to perform: %s on resource: "%s" because %s`, action, resource, reason))
}

const (
	key1 = "AWSLogs/o-example/444455556666/CloudTrail/us-east-1/2026/12/03/f1.json.gz"
	key2 = "AWSLogs/o-example/444455556666/CloudTrail/us-east-1/2026/12/03/f2.json.gz"
)

func TestAccessDenial(t *testing.T) {
	bucketReason := "no resource-based policy allows the s3:GetObject action"
	for _, c := range []struct {
		name      string
		err       error
		files     int
		cause     string
		checkHas  string
		firstHas  string
		notInBody string
	}{
		{
			name: "two files, no bucket policy",
			err: errors.Join(
				sdkDenied(key1, "s3:GetObject", "arn:aws:s3:::trail-bucket/"+key1, bucketReason),
				sdkDenied(key2, "s3:GetObject", "arn:aws:s3:::trail-bucket/"+key2, bucketReason)),
			files:     2,
			cause:     "S3 refused s3:GetObject on 2 trail files in bucket trail-bucket to the guard's role guardrail-msp_a-GuardRole-ABC, because no bucket policy statement allows it.",
			checkHas:  "Object Ownership is Bucket owner enforced",
			firstHas:  "f1.json.gz",
			notInBody: "f2.json.gz",
		},
		{
			name:     "kms decrypt",
			err:      sdkDenied(key1, "kms:Decrypt", "arn:aws:kms:us-east-1:444455556666:key/k-1", "no resource-based policy allows the kms:Decrypt action"),
			files:    1,
			cause:    "KMS refused kms:Decrypt on 1 trail file with KMS key arn:aws:kms:us-east-1:444455556666:key/k-1 to the guard's role guardrail-msp_a-GuardRole-ABC, because no key policy statement allows it.",
			checkHas: "Check the key policy",
		},
		{
			name:     "explicit deny",
			err:      sdkDenied(key1, "s3:GetObject", "arn:aws:s3:::trail-bucket/"+key1, "an explicit deny in a service control policy"),
			files:    1,
			cause:    "S3 refused s3:GetObject on 1 trail file in bucket trail-bucket to the guard's role guardrail-msp_a-GuardRole-ABC, because a policy explicitly denies it.",
			checkHas: "service control policy",
		},
		{
			name:     "no identity-based policy",
			err:      sdkDenied(key1, "s3:GetObject", "arn:aws:s3:::other-bucket/"+key1, "no identity-based policy allows the s3:GetObject action"),
			files:    1,
			cause:    "S3 refused s3:GetObject on 1 trail file in bucket other-bucket to the guard's role guardrail-msp_a-GuardRole-ABC, because the guard's role isn't allowed it.",
			checkHas: "TrailBucket and TrailKmsKeyArn",
		},
		{
			name:     "listing refused",
			err:      fmt.Errorf("list AWSLogs/: %w", errors.New(`api error AccessDenied: User: arn:aws:sts::111122223333:assumed-role/guardrail-msp_a-GuardRole-ABC/s is not authorized to perform: s3:ListBucket on resource: "arn:aws:s3:::trail-bucket" because no resource-based policy allows the s3:ListBucket action`)),
			files:    0,
			cause:    "S3 refused s3:ListBucket on bucket trail-bucket to the guard's role guardrail-msp_a-GuardRole-ABC, because no bucket policy statement allows it.",
			checkHas: "bucket policy",
		},
		{
			name:     "another form",
			err:      fmt.Errorf("read %s: %w", key1, errors.New("api error AccessDenied: Access Denied")),
			files:    1,
			cause:    "Access to the trail's files was denied.",
			checkHas: "key policy if the trail is encrypted",
		},
		{
			name:     "escaped quotes in a recorded error",
			err:      fmt.Errorf("read %s: %w", key1, errors.New(`api error AccessDenied: User: arn:aws:sts::1:assumed-role/r/s is not authorized to perform: s3:GetObject on resource: \"arn:aws:s3:::trail-bucket/k\" because no resource-based policy allows it`)),
			files:    1,
			cause:    "S3 refused s3:GetObject on 1 trail file in bucket trail-bucket to the guard's role r, because no bucket policy statement allows it.",
			checkHas: "bucket policy",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !isAccessError(c.err) {
				t.Fatal("not an access error")
			}
			d, ok := accessDenial(c.err)
			if !ok {
				t.Fatal("no denial")
			}
			if d.Files != c.files || d.cause() != c.cause || !strings.Contains(d.check(), c.checkHas) {
				t.Errorf("files %d\ncause %q\ncheck %q", d.Files, d.cause(), d.check())
			}
			first := d.firstErr().Error()
			if c.firstHas != "" && !strings.Contains(first, c.firstHas) {
				t.Errorf("first error %q", first)
			}
			if c.notInBody != "" && strings.Contains(first+d.cause()+d.check(), c.notInBody) {
				t.Errorf("second file's error leaked: %q", first)
			}
		})
	}
	if _, ok := accessDenial(errors.New("timeout")); ok || isAccessError(errors.New("timeout")) || isAccessError(nil) {
		t.Error("a timeout is not an access error")
	}
}
