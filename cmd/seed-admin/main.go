package main

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

func main() {
	databaseURL := os.Getenv("DATABASE_URL")
	parsed, err := url.Parse(databaseURL)
	if err != nil || os.Getenv("APP_ENV") != "development" || (parsed.Hostname() != "localhost" && parsed.Hostname() != "127.0.0.1" && parsed.Hostname() != "::1") {
		log.Fatal("requires APP_ENV=development and an explicit loopback DATABASE_URL")
	}
	adminEmail := strings.TrimSpace(os.Getenv("KYBERN_BOOTSTRAP_ADMIN_EMAIL"))
	adminPassword := os.Getenv("KYBERN_BOOTSTRAP_ADMIN_PASSWORD")
	if adminEmail == "" || adminPassword == "" {
		log.Fatal("KYBERN_BOOTSTRAP_ADMIN_EMAIL and KYBERN_BOOTSTRAP_ADMIN_PASSWORD are required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer pool.Close()

	normalizedEmail := strings.ToLower(strings.TrimSpace(adminEmail))

	hasher := identity.NewPasswordHasher()
	hash, err := hasher.Hash([]byte(adminPassword))
	if err != nil {
		log.Fatalf("hash password: %v", err)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		log.Fatalf("begin tx: %v", err)
	}
	defer tx.Rollback(ctx)

	// Check if admin user already exists
	var existingUserID string
	err = tx.QueryRow(ctx, "SELECT id FROM auth.users WHERE normalized_email = $1", normalizedEmail).Scan(&existingUserID)
	if err == nil {
		fmt.Printf("Admin user already exists with ID: %s\n", existingUserID)
		return
	} else if err != pgx.ErrNoRows {
		log.Fatalf("query existing user: %v", err)
	}

	// 1. Insert user
	var userID string
	err = tx.QueryRow(ctx, `
		INSERT INTO auth.users (email, normalized_email, status, status_changed_at, email_verified_at, created_at, updated_at)
		VALUES ($1, $2, 'active', now(), now(), now(), now())
		RETURNING id
	`, adminEmail, normalizedEmail).Scan(&userID)
	if err != nil {
		log.Fatalf("insert user: %v", err)
	}

	// 2. Insert password credential
	_, err = tx.Exec(ctx, `
		INSERT INTO auth.credentials (user_id, kind, password_algorithm, password_hash, status, must_change_at_next_login, created_at, updated_at)
		VALUES ($1, 'password', 'argon2id', $2, 'active', true, now(), now())
	`, userID, hash.Encoded())
	if err != nil {
		log.Fatalf("insert credential: %v", err)
	}

	// 3. Assign platform.admin role
	var roleID string
	err = tx.QueryRow(ctx, "SELECT id FROM auth.roles WHERE role_key = 'platform.admin'").Scan(&roleID)
	if err != nil {
		log.Fatalf("find platform.admin role: %v", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO auth.role_assignments (user_id, role_id, granted_at)
		VALUES ($1, $2, now())
	`, userID, roleID)
	if err != nil {
		log.Fatalf("assign role: %v", err)
	}

	if err := tx.Commit(ctx); err != nil {
		log.Fatalf("commit tx: %v", err)
	}

	fmt.Println("Development administrator created; password change is required on first sign-in.")
}
