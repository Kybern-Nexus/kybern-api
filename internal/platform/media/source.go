package media

import (
	"context"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type SourceObject struct {
	Body        io.ReadCloser
	SizeBytes   int64
	ContentType string
	ETag        string
	VersionID   string
}
type Source interface {
	OpenSource(context.Context, string, string, string) (SourceObject, error)
}
type readOnlyS3 struct {
	client         S3Client
	bucket, prefix string
}

// Expose only GET to the importer. The dedicated AWS role must additionally
// enforce read-only source access and destination-prefix-only immutable writes.
func NewReadOnlyS3(client S3Client, bucket, prefix string) (Source, error) {
	if client == nil || bucket == "" || prefix == "" || !strings.HasSuffix(prefix, "/") || path.Clean(prefix)+"/" != prefix {
		return nil, errors.New("invalid private source boundary")
	}
	return &readOnlyS3{client: client, bucket: bucket, prefix: prefix}, nil
}
func (s *readOnlyS3) OpenSource(ctx context.Context, key, etag, version string) (SourceObject, error) {
	if !strings.HasPrefix(key, s.prefix) || path.Clean(key) != key || strings.Contains(key, "\\") || etag == "" {
		return SourceObject{}, ErrMismatch
	}
	input := &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key), IfMatch: aws.String(etag)}
	if version != "" {
		input.VersionId = aws.String(version)
	}
	out, err := s.client.GetObject(ctx, input)
	if err != nil {
		return SourceObject{}, errors.New("private source object unavailable")
	}
	if out.Body == nil || aws.ToString(out.ETag) != etag || version != "" && aws.ToString(out.VersionId) != version {
		if out.Body != nil {
			_ = out.Body.Close()
		}
		return SourceObject{}, ErrMismatch
	}
	return SourceObject{Body: out.Body, SizeBytes: aws.ToInt64(out.ContentLength), ContentType: aws.ToString(out.ContentType), ETag: aws.ToString(out.ETag), VersionID: aws.ToString(out.VersionId)}, nil
}
