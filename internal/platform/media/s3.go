package media

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

type S3Client interface {
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	HeadObject(context.Context, *s3.HeadObjectInput, ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}
type S3 struct {
	client S3Client
	bucket string
}

func NewS3(client S3Client, bucket string) (*S3, error) {
	if client == nil || strings.TrimSpace(bucket) == "" {
		return nil, errors.New("media client and bucket are required")
	}
	return &S3{client: client, bucket: bucket}, nil
}

// LoadS3 is explicitly enabled; missing configuration never falls back to public
// storage or local files. Credentials use the SDK's standard credential chain.
func LoadS3(ctx context.Context, environment string) (Storage, error) {
	enabled, err := strconv.ParseBool(strings.TrimSpace(envDefault("MEDIA_S3_ENABLED", "false")))
	if err != nil {
		return nil, errors.New("invalid MEDIA_S3_ENABLED")
	}
	if !enabled {
		return nil, nil
	}
	bucket, region := strings.TrimSpace(os.Getenv("MEDIA_S3_BUCKET")), strings.TrimSpace(os.Getenv("AWS_REGION"))
	if bucket == "" || region == "" {
		return nil, errors.New("enabled media requires MEDIA_S3_BUCKET and AWS_REGION")
	}
	endpoint := strings.TrimSpace(os.Getenv("MEDIA_S3_ENDPOINT"))
	if endpoint != "" {
		u, e := url.Parse(endpoint)
		if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(environment == "development" && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
			return nil, errors.New("invalid private media endpoint")
		}
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, errors.New("media credentials configuration unavailable")
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
			o.UsePathStyle = true
		}
	})
	return NewS3(client, bucket)
}
func envDefault(name, fallback string) string {
	if s := os.Getenv(name); s != "" {
		return s
	}
	return fallback
}
func objectMetadata(m Metadata) map[string]string {
	out := map[string]string{"filename": base64.RawURLEncoding.EncodeToString([]byte(m.Filename)), "sha256": m.SHA256}
	if m.MigrationRunID != "" {
		out["migration-run-id"] = m.MigrationRunID
		out["migration-intent-sha256"] = m.MigrationIntentSHA256
	}
	return out
}
func (s *S3) Put(ctx context.Context, key string, m Metadata, body io.ReadSeeker) error {
	digest, err := hex.DecodeString(m.SHA256)
	if err != nil || len(digest) != 32 {
		return ErrMismatch
	}
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket), Key: aws.String(key), Body: body,
		ContentLength: aws.Int64(m.SizeBytes), ContentType: aws.String(m.ContentType),
		Metadata: objectMetadata(m), ChecksumSHA256: aws.String(base64.StdEncoding.EncodeToString(digest)),
		IfNoneMatch: aws.String("*"), ServerSideEncryption: types.ServerSideEncryptionAes256,
	})
	if err != nil {
		return errors.New("private media upload unavailable")
	}
	return nil
}
func (s *S3) Verify(ctx context.Context, key string, m Metadata) error {
	_, err := s.verifiedHead(ctx, key, m)
	return err
}
func (s *S3) verifiedHead(ctx context.Context, key string, m Metadata) (*s3.HeadObjectOutput, error) {
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key)})
	if err != nil {
		var apiErr smithy.APIError
		if errors.As(err, &apiErr) && (apiErr.ErrorCode() == "NotFound" || apiErr.ErrorCode() == "NoSuchKey") {
			return nil, fmt.Errorf("%w: %w", ErrMismatch, ErrNotFound)
		}
		return nil, errors.New("private media verification unavailable")
	}
	if aws.ToInt64(out.ContentLength) != m.SizeBytes || aws.ToString(out.ContentType) != m.ContentType || out.Metadata["sha256"] != m.SHA256 || out.Metadata["filename"] != objectMetadata(m)["filename"] {
		return nil, ErrMismatch
	}
	if m.MigrationRunID != "" && (out.Metadata["migration-run-id"] != m.MigrationRunID || out.Metadata["migration-intent-sha256"] != m.MigrationIntentSHA256 || out.ServerSideEncryption != types.ServerSideEncryptionAes256) {
		return nil, ErrMismatch
	}
	return out, nil
}
func (s *S3) Open(ctx context.Context, key string, m Metadata) (io.ReadCloser, error) {
	head, err := s.verifiedHead(ctx, key, m)
	if err != nil {
		return nil, err
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(key), IfMatch: head.ETag})
	if err != nil {
		return nil, errors.New("private media read unavailable")
	}
	if aws.ToInt64(out.ContentLength) != m.SizeBytes || aws.ToString(out.ContentType) != m.ContentType {
		out.Body.Close()
		return nil, fmt.Errorf("%w: object changed", ErrMismatch)
	}
	return out.Body, nil
}
