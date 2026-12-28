package main

import (
	"context"
	"flag"
	"fmt"
	"gohst/app/config"
	"gohst/app/repositories/postgres"
	frameworkconfig "gohst/internal/config"
	"gohst/internal/db"
	"os"
	"strings"
	"time"
)

func main() {
	email := flag.String("account-email", "", "Existing staff account email")
	legacy := flag.Int64("legacy-user-id", 0, "Explicit reviewed legacy staff ID")
	flag.Parse()
	if *email == "" || *legacy <= 0 {
		fmt.Fprintln(os.Stderr, "Supply -account-email and -legacy-user-id for a reviewed staff history link")
		os.Exit(1)
	}
	if err := frameworkconfig.LoadEnv(".env"); err != nil {
		fmt.Fprintln(os.Stderr, "Configuration unavailable")
		os.Exit(1)
	}
	frameworkconfig.RegisterAppConfig(config.InitAppConfig())
	frameworkconfig.InitConfig()
	if !config.App.IsDevelopment() {
		fmt.Fprintln(os.Stderr, "Development history linking only")
		os.Exit(1)
	}
	db.InitDBPool(config.CreateDBConfigs())
	defer db.CloseDBPool()
	pool := db.GetPrimaryDB().DB
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	account, err := postgres.NewAccounts(pool).FindByEmail(ctx, strings.ToLower(strings.TrimSpace(*email)))
	if err == nil {
		err = postgres.NewActivity(pool).LinkLegacyProfile(ctx, account.ID, *legacy)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "History link was not created; verify the explicit identity mapping and existing ownership")
		os.Exit(1)
	}
	fmt.Println("Linked the reviewed staff notification profile. Existing read states and preferences were preserved; no roles or credentials changed.")
}
