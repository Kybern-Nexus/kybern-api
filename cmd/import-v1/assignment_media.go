package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/v1import"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func runAssignmentMedia(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	if len(args) != 3 {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	raw, e := readBounded(args[1], v1import.MaxIdentityReviewBytes)
	sig, se := readBounded(args[2], 256)
	key, ke := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_REVIEW_KEY"))
	if e != nil || se != nil || ke != nil || len(key) != ed25519.PublicKeySize {
		fmt.Fprintln(diagnostics, v1import.ErrConfig)
		return 1
	}
	signature, e := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(sig)))
	if e != nil {
		fmt.Fprintln(diagnostics, v1import.ErrConfig)
		return 1
	}
	v, e := v1import.VerifyAssignmentMedia(raw, signature, key, time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	boundary, source, target, e := assignmentMediaStorage(ctx, env)
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	mode := "validate"
	if args[0] == "copy-assignment-media" {
		mode = "copy"
	}
	if args[0] == "verify-assignment-media-copy" {
		mode = "verify"
	}
	r, e := v1import.RunAssignmentMediaCopy(ctx, v, env("KYBERN_IMPORT_DATABASE_URL"), mode, boundary, source, target)
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	return 0
}
func assignmentMediaStorage(ctx context.Context, env func(string) string) (v1import.MediaCopyBoundary, media.Source, media.Storage, error) {
	b := v1import.MediaCopyBoundary{SourceBucket: env("KYBERN_IMPORT_MEDIA_SOURCE_BUCKET"), SourcePrefix: env("KYBERN_IMPORT_MEDIA_SOURCE_PREFIX"), TargetBucket: env("KYBERN_IMPORT_MEDIA_TARGET_BUCKET"), TargetPrefix: env("KYBERN_IMPORT_MEDIA_TARGET_PREFIX")}
	if env("KYBERN_IMPORT_MEDIA_ENABLED") != "true" || env("AWS_REGION") == "" || b.SourceBucket == "" || b.SourcePrefix == "" || b.TargetBucket == "" || b.TargetPrefix == "" {
		return b, nil, nil, v1import.ErrConfig
	}
	endpoint := env("KYBERN_IMPORT_MEDIA_ENDPOINT")
	if endpoint != "" {
		u, e := url.Parse(endpoint)
		if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || (u.Scheme != "https" && !(env("KYBERN_IMPORT_MEDIA_ENVIRONMENT") == "development" && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
			return b, nil, nil, v1import.ErrConfig
		}
	}
	cfg, e := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(env("AWS_REGION")))
	if e != nil {
		return b, nil, nil, v1import.ErrUnavailable
	}
	sourceCfg := cfg
	if region := env("KYBERN_IMPORT_MEDIA_SOURCE_REGION"); region != "" {
		sourceCfg.Region = region
	}
	options := func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
			o.UsePathStyle = true
		}
	}
	source, e := media.NewReadOnlyS3(s3.NewFromConfig(sourceCfg, options), b.SourceBucket, b.SourcePrefix)
	if e != nil {
		return b, nil, nil, v1import.ErrConfig
	}
	target, e := media.NewS3(s3.NewFromConfig(cfg, options), b.TargetBucket)
	if e != nil {
		return b, nil, nil, v1import.ErrConfig
	}
	return b, source, target, nil
}
