package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/v1import"
)

func runLearningSessions(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	if len(args) == 1 && args[0] == "inspect-learning-sessions" {
		r, err := v1import.InspectLearningSessions(ctx, env("KYBERN_V1_DATABASE_URL"))
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		if json.NewEncoder(out).Encode(r) != nil {
			return 1
		}
		return 0
	}
	if len(args) != 3 || args[0] == "inspect-learning-sessions" {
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
	v, e := v1import.VerifyLearningSessions(raw, signature, key, time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	r, e := v1import.RunLearningSessions(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"), strings.TrimSuffix(args[0], "-learning-sessions"))
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	return 0
}
