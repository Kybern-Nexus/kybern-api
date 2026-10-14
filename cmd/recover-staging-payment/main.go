package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/billing/paystack"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"os"
	"strings"
	"time"
)

func main() {
	email := flag.String("email", "", "affected account")
	applicationID := flag.String("application", "", "existing application")
	confirm := flag.Bool("confirm", false, "apply provider-verified result")
	flag.Parse()
	if err := run(*email, *applicationID, *confirm); err != nil {
		fmt.Fprintln(os.Stderr, "Recovery failed:", err)
		os.Exit(1)
	}
}
func run(email, id string, confirm bool) error {
	key, config, err := paystack.LoadConfigFromEnvironment()
	if err != nil {
		return err
	}
	if !confirm || !strings.HasPrefix(key, "sk_test_") || email == "" || id == "" {
		return fmt.Errorf("requires explicit confirmation, test-mode provider key and selected account/application")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	db, err := database.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return fmt.Errorf("database unavailable")
	}
	defer db.Close()
	var databaseName string
	if err := db.QueryRow(ctx, `SELECT current_database()`).Scan(&databaseName); err != nil || databaseName != "kybern_v2_staging" {
		return fmt.Errorf("requires the dedicated staging database")
	}
	user, err := identity.NewUserRepository(db).FindByEmail(ctx, email)
	if err != nil {
		return fmt.Errorf("account not found")
	}
	application, err := academy.NewPostgreSQLApplicationEnrollmentStore(db).FindApplication(ctx, academy.ApplicationID(id))
	if err != nil || application.ApplicantUserID != academy.UserID(user.ID) {
		return fmt.Errorf("application ownership mismatch")
	}
	provider, err := paystack.NewClient(key, config, nil)
	if err != nil {
		return err
	}
	service, err := billing.NewPaymentRecoveryService(db, provider)
	if err != nil {
		return err
	}
	status, err := service.CheckEnrollment(ctx, billing.UserID(user.ID), billing.SubjectID(application.ID))
	if err != nil {
		return err
	}
	fmt.Println("Provider-backed recovery result:", status)
	return nil
}
