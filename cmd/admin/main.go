package main

import (
	"context"
	"flag"
	"fmt"
	appConfig "gohst/app/config"
	"gohst/internal/config"
	"gohst/internal/db"
	"gohst/internal/utils"
	"io"
	"log"
	"net/mail"
	"os"
	"strings"
	"time"
)

func main() {
	email := flag.String("email", "", "Staff email address")
	first := flag.String("first-name", "", "First name")
	last := flag.String("last-name", "", "Last name")
	passwordStdin := flag.Bool("password-stdin", false, "Read password from standard input")
	flag.Parse()
	*email = strings.ToLower(strings.TrimSpace(*email))
	address, err := mail.ParseAddress(*email)
	if err != nil || address.Address != *email || strings.TrimSpace(*first) == "" || strings.TrimSpace(*last) == "" || !*passwordStdin {
		log.Fatal("Usage: admin -email you@company.com -first-name First -last-name Last -password-stdin")
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1026))
	if err != nil {
		log.Fatal("Unable to read password")
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if len(password) < 12 || len(password) > 1024 {
		log.Fatal("Use a password between 12 and 1024 bytes")
	}
	hash, err := utils.HashPassword(password)
	if err != nil {
		log.Fatal("Unable to hash password")
	}
	if _, err := os.Stat(".env"); err == nil {
		if err := config.LoadEnv(".env"); err != nil {
			log.Fatal(err)
		}
	}
	config.RegisterAppConfig(appConfig.InitAppConfig())
	config.InitConfig()
	db.InitDBPool(appConfig.CreateDBConfigs())
	defer db.CloseDBPool()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := db.GetPrimaryDB().DB.BeginTx(ctx, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT set_config('record_audit.actor_kind','system',true),set_config('record_audit.actor_label','Staff provisioning CLI',true),set_config('record_audit.operation','cli.admin.create',true)`); err != nil {
		log.Fatal("Unable to initialize account provenance")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO roles (name,description) VALUES ('admin','DOA Manager administrator') ON CONFLICT (name) DO NOTHING`)
	if err != nil {
		log.Fatal("Unable to create staff role")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO users (firstname,lastname,email,password_hash,role_id,active) VALUES ($1,$2,$3,$4,(SELECT id FROM roles WHERE name='admin'),true)`, strings.TrimSpace(*first), strings.TrimSpace(*last), *email, hash)
	if err != nil {
		log.Fatal("Unable to create account; check for an existing email or unapplied migrations")
	}
	if err := tx.Commit(); err != nil {
		log.Fatal("Unable to commit account")
	}
	fmt.Println("Staff administrator created. Sign in at /auth/login.")
}
