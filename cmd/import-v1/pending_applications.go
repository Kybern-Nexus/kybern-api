package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/v1import"
)

func runPendingApplications(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	if len(args) == 1 && args[0] == "inspect-pending-applications" {
		s, err := v1import.InspectPendingApplications(ctx, env("KYBERN_V1_DATABASE_URL"))
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		if json.NewEncoder(out).Encode(s) != nil {
			return 1
		}
		return 0
	}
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
	v, e := v1import.VerifyPendingApplications(raw, signature, key, time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	if args[0] == "reconcile-pending-applications" {
		r, err := v1import.ReconcilePendingApplications(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		if json.NewEncoder(out).Encode(r) != nil {
			return 1
		}
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		return 0
	}
	r, e := v1import.RunPendingApplications(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"), args[0] == "apply-pending-applications")
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	return 0
}
