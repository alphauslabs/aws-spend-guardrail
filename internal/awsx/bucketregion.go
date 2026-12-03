package awsx

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// HeadBucketAPI is the part of S3 BucketRegion uses.
type HeadBucketAPI interface {
	HeadBucket(context.Context, *s3.HeadBucketInput, ...func(*s3.Options)) (*s3.HeadBucketOutput, error)
}

// BucketRegion finds a bucket's region without needing permission to read
// it (fix-ai-guard-start D1). S3 refuses GetBucketLocation at the us-east-1
// endpoint to a principal from another account, even when the bucket policy
// allows it, but every HeadBucket response names the bucket's region in its
// x-amz-bucket-region header, a refused one (403) or a redirect (301)
// included. api should be a us-east-1 client.
func BucketRegion(ctx context.Context, api HeadBucketAPI, bucket string) (string, error) {
	out, err := api.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(bucket)})
	if err == nil {
		if r := aws.ToString(out.BucketRegion); r != "" {
			return r, nil
		}
		return "us-east-1", nil
	}
	var re *awshttp.ResponseError
	if errors.As(err, &re) && re.Response != nil && re.Response.Response != nil {
		if r := re.Response.Header.Get("X-Amz-Bucket-Region"); r != "" {
			return r, nil
		}
		if re.HTTPStatusCode() == http.StatusNotFound {
			return "", fmt.Errorf("bucket %s doesn't exist", bucket)
		}
	}
	return "", fmt.Errorf("find the region of bucket %s: %w", bucket, err)
}
