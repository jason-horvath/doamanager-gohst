package main

import (
	"context"
	"encoding/json"
	"flag"
	appConfig "gohst/app/config"
	"gohst/app/mailarchive"
	"gohst/internal/config"
	"gohst/internal/db"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	path := flag.String("file", "", "Verified private .ndjson.gz source export")
	repair := flag.Bool("repair-dates", false, "Reconcile derived dates against the same byte-verified source, preserving all original evidence")
	actor := flag.Int64("actor-id", 0, "Optional native administrator importing the archive")
	flag.Parse()
	if *path == "" {
		log.Fatal("Use -file with a completed read-only mail archive export")
	}
	if _, e := os.Stat(".env"); e == nil {
		if e = config.LoadEnv(".env"); e != nil {
			log.Fatal(e)
		}
	}
	config.RegisterAppConfig(appConfig.InitAppConfig())
	config.InitConfig()
	db.InitDBPool(appConfig.CreateDBConfigs())
	defer db.CloseDBPool()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var out mailarchive.Result
	var e error
	if *repair {
		out, e = mailarchive.ReprojectDates(ctx, db.GetPrimaryDB().DB, *path)
	} else {
		out, e = mailarchive.Import(ctx, db.GetPrimaryDB().DB, *path, *actor)
	}
	if e != nil {
		log.Fatal("Mail archive import failed: ", e)
	}
	json.NewEncoder(os.Stdout).Encode(out)
}
