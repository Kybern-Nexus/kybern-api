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
	applyWrite := len(args) > 0 && args[0] == "apply-academy-enrollments"
	studentAccess := len(args) > 0 && args[0] == "apply-student-access"
	targetReconciliation := len(args) > 0 && args[0] == "reconcile-financial-target"
	applyApproval := len(args) > 0 && (args[0] == "validate-academy-apply-approval" || applyWrite || studentAccess || targetReconciliation)
	offset, expected := 1, 12
	approvalOffset := 1
	if applyApproval {
		offset, expected = 3, 14
	}
	if studentAccess {
		offset, expected, approvalOffset = 5, 16, 3
	}
	if len(args) != expected {
		fmt.Fprint(diagnostics, usage)
		return 2
	}
	limits := []int{v1import.MaxIdentityReviewBytes, 256, v1import.MaxIdentityReviewBytes, 256, v1import.MaxIdentityReviewBytes, 256, v1import.MaxIdentityReviewBytes, 256, v1import.MaxFinancialEvidenceBytes, v1import.MaxIdentityReviewBytes, 256}
	files := make([][]byte, len(limits))
	for i, limit := range limits {
		data, err := readBounded(args[i+offset], limit)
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
	if applyApproval {
		raw, e := readBounded(args[approvalOffset], v1import.MaxConfigBytes)
		if e != nil {
			fmt.Fprintln(diagnostics, "cannot read bounded Academy apply approval")
			return 2
		}
		encoded, e := readBounded(args[approvalOffset+1], 256)
		if e != nil {
			fmt.Fprintln(diagnostics, "cannot read bounded Academy apply signature")
			return 2
		}
		sig, e := base64.StdEncoding.DecodeString(string(encoded))
		if e != nil {
			fmt.Fprintln(diagnostics, "invalid Academy apply signature encoding")
			return 2
		}
		approval, e := v1import.VerifyAcademyApplyApproval(raw, sig, ed25519.PublicKey(key), v, time.Now())
		if e != nil {
			fmt.Fprintln(diagnostics, e)
			return 2
		}
		if studentAccess {
			accessRaw, e := readBounded(args[1], v1import.MaxIdentityReviewBytes)
			if e != nil {
				fmt.Fprintln(diagnostics, "cannot read bounded student access approval")
				return 2
			}
			encoded, e := readBounded(args[2], 256)
			if e != nil {
				fmt.Fprintln(diagnostics, "cannot read bounded student access signature")
				return 2
			}
			sig, e := base64.StdEncoding.DecodeString(string(encoded))
			if e != nil {
				fmt.Fprintln(diagnostics, "invalid student access signature encoding")
				return 2
			}
			access, e := v1import.VerifyStudentAccess(accessRaw, sig, ed25519.PublicKey(key), approval, time.Now())
			if e != nil {
				fmt.Fprintln(diagnostics, e)
				return 2
			}
			r, err = v1import.ApplyStudentAccess(ctx, access, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		} else if applyWrite {
			r, err = v1import.ApplyAcademyEnrollments(ctx, approval, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		} else if targetReconciliation {
			r, err = v1import.ReconcileFinancialTarget(ctx, approval, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		} else {
			r, err = v1import.ValidateAcademyApplyApproval(ctx, approval, env("KYBERN_V1_DATABASE_URL"), env("KYBERN_IMPORT_DATABASE_URL"))
		}
	} else if project && args[0] == "preview-academy-projection" {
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
