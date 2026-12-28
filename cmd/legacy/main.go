package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	appConfig "gohst/app/config"
	"gohst/app/migration"
	"gohst/internal/config"
	"gohst/internal/db"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: legacy export|export-notes|export-flights|export-contracts|export-documents|export-vendor-notes -out <private.ndjson> | import|import-notes|import-flights|import-contracts|import-documents|import-vendor-notes -file <private.ndjson> | verify-notes|verify-flights|verify-contracts|verify-documents|verify-vendor-notes|verify-coverage | import-coverage|import-production -file <private.ndjson>")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	switch os.Args[1] {
	case "export-campaign-catalog", "export", "export-financial", "export-notes", "export-flights", "export-contracts", "export-documents", "export-vendor-notes":
		flags := flag.NewFlagSet("export", flag.ContinueOnError)
		out := flags.String("out", "", "Private output file (new file only)")
		container := flags.String("container", "multi-host-doamanager-mysql-1", "DOA MySQL container")
		if err := flags.Parse(os.Args[2:]); err != nil {
			return err
		}
		if *out == "" {
			return errors.New("-out is required")
		}
		// Credentials remain inside the source container environment, never CLI args.
		command := func(sql string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, "docker", "exec", "-i", *container, "sh", "-c", `MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager`)
			cmd.Stdin = strings.NewReader(sql)
			return cmd
		}
		tables := migration.Tables
		if os.Args[1] == "export-campaign-catalog" {
			tables = migration.CampaignCatalogTables
		}
		if os.Args[1] == "export-financial" {
			tables = migration.FinancialTables
		}
		if os.Args[1] == "export-notes" {
			tables = migration.NoteTables
		}
		if os.Args[1] == "export-flights" {
			tables = migration.FlightTables
		}
		if os.Args[1] == "export-contracts" {
			tables = migration.ContractTables
		}
		if os.Args[1] == "export-documents" {
			tables = migration.DocumentTables
		}
		if os.Args[1] == "export-vendor-notes" {
			tables = migration.VendorNoteTables
		}
		list := make([]string, len(tables))
		for i, table := range tables {
			list[i] = "'" + table + "'"
		}
		metadataSQL := "SET SESSION TRANSACTION READ ONLY; SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE,'charset',CHARACTER_SET_NAME) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME IN (" + strings.Join(list, ",") + ") ORDER BY TABLE_NAME,ORDINAL_POSITION;"
		raw, err := command(metadataSQL).Output()
		if err != nil {
			return errors.New("unable to read DOA source schema; ensure the MySQL container is running")
		}
		columns := map[string][]migration.Column{}
		for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
			var column struct {
				Table   string `json:"table"`
				Name    string `json:"name"`
				Type    string `json:"type"`
				Charset string `json:"charset"`
			}
			if err = json.Unmarshal(line, &column); err != nil {
				return err
			}
			columns[column.Table] = append(columns[column.Table], migration.Column{Name: column.Name, Type: column.Type, Charset: column.Charset})
		}
		exportSQL := migration.ExportSQL
		if os.Args[1] == "export-campaign-catalog" {
			exportSQL = migration.CampaignCatalogExportSQL
		}
		if os.Args[1] == "export-financial" {
			exportSQL = migration.FinancialExportSQL
		}
		if os.Args[1] == "export-notes" {
			exportSQL = migration.NotesExportSQL
		}
		if os.Args[1] == "export-flights" {
			exportSQL = migration.FlightsExportSQL
		}
		if os.Args[1] == "export-contracts" {
			exportSQL = migration.ContractsExportSQL
		}
		if os.Args[1] == "export-documents" {
			exportSQL = migration.DocumentsExportSQL
		}
		if os.Args[1] == "export-vendor-notes" {
			exportSQL = migration.VendorNotesExportSQL
		}
		sql, err := exportSQL(columns, time.Now())
		if err != nil {
			return err
		}
		file, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		cmd := command(sql)
		cmd.Stdout = file
		err = cmd.Run()
		if err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(*out)
			return errors.New("export failed; incomplete output removed")
		}
		fmt.Println("Exported the requested complete source tables from one read-only DOA snapshot. Keep the private export outside version control.")
		return nil
	case "import-campaign-catalog", "import-financial", "import-planner-targets", "import-geography", "import-production", "import-grid", "import-image-history", "import", "import-notes", "import-flights", "verify-notes", "verify-flights", "import-contracts", "verify-contracts", "import-documents", "verify-documents", "import-vendor-notes", "verify-vendor-notes", "import-coverage", "verify-coverage", "import-pdf-directions":
		flags := flag.NewFlagSet("import", flag.ContinueOnError)
		file := flags.String("file", "", "Export file")
		if err := flags.Parse(os.Args[2:]); err != nil {
			return err
		}
		if *file == "" && os.Args[1] != "verify-notes" && os.Args[1] != "verify-flights" && os.Args[1] != "verify-contracts" && os.Args[1] != "verify-documents" && os.Args[1] != "verify-vendor-notes" && os.Args[1] != "verify-coverage" {
			return errors.New("-file is required")
		}
		if _, err := os.Stat(".env"); err == nil {
			if err = config.LoadEnv(".env"); err != nil {
				return err
			}
		}
		config.RegisterAppConfig(appConfig.InitAppConfig())
		config.InitConfig()
		if !appConfig.App.IsDevelopment() {
			return errors.New("this first-slice importer is restricted to development databases")
		}
		db.InitDBPool(appConfig.CreateDBConfigs())
		defer db.CloseDBPool()
		if os.Args[1] == "verify-coverage" {
			report, e := migration.VerifyCoverageIndex(ctx, db.GetPrimaryDB().DB)
			if e != nil {
				return e
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(report)
		}
		if os.Args[1] == "verify-vendor-notes" {
			report, e := migration.VerifyVendorNotes(ctx, db.GetPrimaryDB().DB)
			if e != nil {
				return e
			}
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			if e = enc.Encode(report); e != nil {
				return e
			}
			if report.Differences != 0 {
				return errors.New("vendor note source differs")
			}
			return nil
		}
		if os.Args[1] == "verify-documents" {
			report, e := migration.VerifyDocuments(ctx, db.GetPrimaryDB().DB)
			if e != nil {
				return e
			}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			if e = encoder.Encode(report); e != nil {
				return e
			}
			if report.FieldDifferences != 0 || report.DeletionDifferences != 0 {
				return errors.New("document reconciliation differs")
			}
			return nil
		}
		if os.Args[1] == "verify-contracts" {
			report, err := migration.VerifyContracts(ctx, db.GetPrimaryDB().DB)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			if err = encoder.Encode(report); err != nil {
				return err
			}
			if report.FieldDifferences != 0 || report.DeletionDifferences != 0 || report.OriginalByteDifferences != 0 {
				return errors.New("contract reconciliation found source differences")
			}
			return nil
		}

		if os.Args[1] == "verify-flights" {
			report, err := migration.VerifyFlights(ctx, db.GetPrimaryDB().DB)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			if err = encoder.Encode(report); err != nil {
				return err
			}
			if report.FieldDifferences != 0 || report.DeletionDifferences != 0 {
				return errors.New("flight reconciliation found source differences")
			}
			return nil
		}

		if os.Args[1] == "verify-notes" {
			report, err := migration.VerifyNotes(ctx, db.GetPrimaryDB().DB)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			if err = encoder.Encode(report); err != nil {
				return err
			}
			if report.FieldDifferences != 0 || report.LinkDifferences != 0 {
				return errors.New("note reconciliation has unresolved projection differences")
			}
			return nil
		}
		if os.Args[1] == "import-pdf-directions" {
			return migration.ImportPDFDirections(ctx, db.GetPrimaryDB().DB, *file)
		}
		importSource := migration.Import
		tables := migration.Tables
		if os.Args[1] == "export-financial" {
			tables = migration.FinancialTables
		}
		if os.Args[1] == "import-notes" {
			importSource = migration.ImportNotes
			tables = migration.NoteTables
		}
		if os.Args[1] == "import-flights" {
			importSource = migration.ImportFlights
			tables = migration.FlightTables
		}
		if os.Args[1] == "import-contracts" {
			importSource = migration.ImportContracts
			tables = migration.ContractTables
		}
		if os.Args[1] == "import-documents" {
			importSource = migration.ImportDocuments
			tables = migration.DocumentTables
		}
		if os.Args[1] == "import-planner-targets" {
			report, e := migration.ImportPlannerTargets(ctx, db.GetPrimaryDB().DB, *file)
			if e != nil {
				return e
			}
			fmt.Printf("Planner target source %d (%d records); existing=%v\n", report.SnapshotID, report.Counts["proposal_exclude_locations"], report.Existing)
			return nil
		}
		if os.Args[1] == "import-geography" {
			report, e := migration.ImportGeography(ctx, db.GetPrimaryDB().DB, *file)
			if e != nil {
				return e
			}
			fmt.Printf("Geography snapshot %d (%d source tables); existing=%t\n", report.SnapshotID, len(report.Counts), report.Existing)
			return nil
		}
		if os.Args[1] == "import-production" {
			report, e := migration.ImportProduction(ctx, db.GetPrimaryDB().DB, *file)
			if e != nil {
				return e
			}
			fmt.Printf("Production snapshot %d (%d tables); existing=%t\n", report.SnapshotID, len(report.Counts), report.Existing)
			return nil
		}
		if os.Args[1] == "import-grid" {
			report, e := migration.ImportGrid(ctx, db.GetPrimaryDB().DB, *file)
			if e != nil {
				return e
			}
			fmt.Printf("Grid source snapshot %d (%d tables); existing=%t\n", report.SnapshotID, len(report.Counts), report.Existing)
			return nil
		}
		if os.Args[1] == "import-image-history" {
			report, e := migration.ImportImageHistory(ctx, db.GetPrimaryDB().DB, *file)
			if e != nil {
				return e
			}
			fmt.Printf("Image history snapshot %d (%d tables); existing=%t\n", report.SnapshotID, len(report.Counts), report.Existing)
			return nil
		}
		if os.Args[1] == "import-vendor-notes" {
			importSource = migration.ImportVendorNotes
			tables = migration.VendorNoteTables
		}
		if os.Args[1] == "import-coverage" {
			importSource = migration.ImportCoverageIndex
			tables = migration.CoverageTables
		}
		if os.Args[1] == "import-campaign-catalog" {
			importSource = migration.ImportCampaignCatalog
			tables = migration.CampaignCatalogTables
		}
		if os.Args[1] == "import-financial" {
			importSource = migration.ImportFinancial
			tables = migration.FinancialTables
		}
		result, err := importSource(ctx, db.GetPrimaryDB().DB, *file)
		if err != nil {
			return fmt.Errorf("import rolled back: %w", err)
		}
		if result.Existing {
			fmt.Printf("Snapshot %d was already imported; no rows or active snapshot changed.\n", result.SnapshotID)
			return nil
		}
		if os.Args[1] == "import-financial" {
			fmt.Printf("Imported independent financial snapshot %d; campaign snapshot unchanged:\n", result.SnapshotID)
		} else if os.Args[1] == "import-coverage" {
			fmt.Printf("Imported independent coverage index %d; campaign snapshot unchanged:\n", result.SnapshotID)
		} else if os.Args[1] == "import-vendor-notes" {
			fmt.Printf("Imported independent vendor note snapshot %d; campaign snapshot unchanged:\n", result.SnapshotID)
		} else if os.Args[1] == "import-documents" {
			fmt.Printf("Imported independent document snapshot %d; campaign snapshot unchanged:\n", result.SnapshotID)
		} else if os.Args[1] == "import-contracts" {
			fmt.Printf("Imported independent contract snapshot %d; campaign snapshot unchanged:\n", result.SnapshotID)
		} else if os.Args[1] == "import-flights" {
			fmt.Printf("Imported independent flight snapshot %d; campaign snapshot unchanged:\n", result.SnapshotID)
		} else if os.Args[1] == "import-notes" {
			fmt.Printf("Imported notes snapshot %d after exact count reconciliation; campaign snapshot unchanged:\n", result.SnapshotID)
		} else {
			fmt.Printf("Activated snapshot %d after exact count reconciliation:\n", result.SnapshotID)
		}
		for _, table := range tables {
			if count, ok := result.Counts[table]; ok {
				fmt.Printf("  %s: %d\n", table, count)
			}
		}
		return nil
	default:
		return errors.New("unknown legacy command")
	}
}
