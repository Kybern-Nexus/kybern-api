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

func runAssignmentMediaBinding(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	if len(args) != 5 {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	raw, e := readBounded(args[1], v1import.MaxConfigBytes)
	signed, se := readBounded(args[2], 256)
	staged, pe := readBounded(args[3], v1import.MaxIdentityReviewBytes)
	stageSigned, pse := readBounded(args[4], 256)
	key, ke := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_REVIEW_KEY"))
	if e != nil || se != nil || pe != nil || pse != nil || ke != nil || len(key) != ed25519.PublicKeySize {
		fmt.Fprintln(diagnostics, v1import.ErrConfig)
		return 1
	}
	sig, e := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(signed)))
	proofSig, pe := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(stageSigned)))
	if e != nil || pe != nil {
		fmt.Fprintln(diagnostics, v1import.ErrConfig)
		return 1
	}
	v, e := v1import.VerifyAssignmentMediaBinding(raw, sig, staged, proofSig, key, time.Now())
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	boundary, _, target, e := assignmentMediaStorage(ctx, env)
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	mode := "validate"
	if args[0] == "bind-assignment-media" {
		mode = "bind"
	}
	if args[0] == "reconcile-assignment-media-binding" {
		mode = "reconcile"
	}
	r, e := v1import.RunAssignmentMediaBinding(ctx, v, env("KYBERN_IMPORT_DATABASE_URL"), mode, boundary, target)
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	if e != nil {
		fmt.Fprintln(diagnostics, e)
		return 1
	}
	return 0
}
