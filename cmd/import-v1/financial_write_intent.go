package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/v1import"
)

func runFinancialWriteIntent(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer) int {
	return runFinancialWriteIntentMode(ctx, args, env, out, diagnostics, false)
}

func runFinancialWriteIntentMode(ctx context.Context, args []string, env func(string) string, out, diagnostics io.Writer, project bool) int {
	if len(args) != 12 {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	limits := []int{v1import.MaxIdentityReviewBytes, 256, v1import.MaxIdentityReviewBytes, 256, v1import.MaxIdentityReviewBytes, 256, v1import.MaxIdentityReviewBytes, 256, v1import.MaxFinancialEvidenceBytes, v1import.MaxIdentityReviewBytes, 256}
	files := make([][]byte, len(limits))
	for i, limit := range limits {
		data, err := readBounded(args[i+1], limit)
		if err != nil {
			fmt.Fprintln(diagnostics, "cannot read bounded financial write intent artifacts")
			return 2
		}
		files[i] = data
	}
	key, err := base64.StdEncoding.DecodeString(env("KYBERN_IMPORT_REVIEW_KEY"))
	if err != nil {
		fmt.Fprintln(diagnostics, "invalid financial write intent key configuration")
		return 2
	}
	sigs := map[int][]byte{}
	for _, i := range []int{1, 3, 5, 7, 10} {
		sig, err := base64.StdEncoding.DecodeString(string(files[i]))
		if err != nil {
			fmt.Fprintln(diagnostics, "invalid financial write intent signature encoding")
			return 2
		}
		sigs[i] = sig
	}
	now := time.Now()
	p, err := v1import.VerifyFinancialEvidenceReview(files[6], sigs[7], ed25519.PublicKey(key), files[8], now)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 2
	}
	t, err := v1import.VerifyFinancialTuitionReview(files[9], sigs[10], ed25519.PublicKey(key), now)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 2
	}
	f, err := v1import.VerifyFinancialPlanReview(files[4], sigs[5], ed25519.PublicKey(key), p, t, now)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 2
	}
	e, err := v1import.VerifyAcademyEnrollmentReview(files[2], sigs[3], ed25519.PublicKey(key), now)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 2
	}
	v, err := v1import.VerifyFinancialWriteIntent(files[0], sigs[1], ed25519.PublicKey(key), e, f, now)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 2
	}
	var r any
	if project && args[0] == "preview-academy-projection" {
		r, err = v1import.PreviewAcademyProjection(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
	} else if project {
		r, err = v1import.PreviewFinancialProjection(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
	} else {
		r, err = v1import.ValidateFinancialWriteIntent(ctx, v, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
	}
	if json.NewEncoder(out).Encode(r) != nil {
		return 1
	}
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 1
	}
	return 0
}
