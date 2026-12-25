package main

import (
	"context"
	"errors"
	appConfig "gohst/app/config"
	"gohst/app/integrationconfig"
	"gohst/app/integrations/checks"
	"gohst/app/integrations/confirmationsmtp"
	"gohst/app/integrations/gemini"
	"gohst/app/integrations/geocodio"
	quickbooks "gohst/app/integrations/quickbooks"
	"gohst/app/integrations/sendgrid"
	boardsignal "gohst/app/integrations/signal"
	"gohst/app/repositories/postgres"
	appRoutes "gohst/app/routes"
	"gohst/app/services"
	"gohst/app/storage"
	"gohst/internal/config"
	"gohst/internal/db"
	"gohst/internal/render"
	"gohst/internal/routes"
	"gohst/internal/session"
	"gohst/views/layouts"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // Keep Eastern RFP deadlines available in minimal deployment images.
)

func main() {
	if _, err := os.Stat(".env"); err == nil {
		if err := config.LoadEnv(".env"); err != nil {
			slog.Error("configuration unavailable", "error", err)
			os.Exit(1)
		}
	}
	config.RegisterAppConfig(appConfig.InitAppConfig())
	config.InitConfig()
	db.InitDBPool(appConfig.CreateDBConfigs())
	defer db.CloseDBPool()
	pool := db.GetPrimaryDB().DB
	pool.SetMaxOpenConns(10)
	pool.SetMaxIdleConns(5)
	pool.SetConnMaxLifetime(30 * time.Minute)
	session.Init()
	accounts, err := services.NewAccountService(postgres.NewAccounts(pool))
	if err != nil {
		slog.Error("account service unavailable", "error", err)
		os.Exit(1)
	}
	render.RegisterLayout("layouts/default", layouts.Default)
	render.RegisterLayout("layouts/auth", layouts.Auth)
	render.RegisterLayout("layouts/workspace", layouts.Workspace)
	render.RegisterLayout("layouts/portal", layouts.Portal)
	directory := services.NewDirectoryService(postgres.NewDirectory(pool))
	campaigns := services.NewCampaignService(postgres.NewCampaigns(pool))
	activityFiles, err := storage.NewActivityLocal(os.Getenv("ACTIVITY_ASSET_ROOT"))
	if err != nil {
		slog.Error("activity storage unavailable", "error", err)
		os.Exit(1)
	}
	defer activityFiles.Close()
	flightRoot := os.Getenv("FLIGHT_ASSET_ROOT")
	if flightRoot == "" {
		flightRoot = ".local/flight-assets"
	}
	flightFiles, err := storage.NewFlightLocal(flightRoot, activityFiles)
	if err != nil {
		slog.Error("creative storage unavailable", "error", err)
		os.Exit(1)
	}
	defer flightFiles.Close()
	contractRoot := os.Getenv("CONTRACT_ASSET_ROOT")
	if contractRoot == "" {
		contractRoot = ".local/contract-assets"
	}
	contractFiles, err := storage.NewFlightLocal(contractRoot, activityFiles)
	if err != nil {
		slog.Error("contract storage unavailable", "error", err)
		os.Exit(1)
	}
	defer contractFiles.Close()
	pdfRoot := os.Getenv("CAMPAIGN_PDF_ROOT")
	if pdfRoot == "" {
		pdfRoot = ".local/campaign-pdfs"
	}
	pdfFiles, err := storage.NewCampaignPDFLocal(pdfRoot)
	if err != nil {
		slog.Error("campaign PDF storage unavailable", "error", err)
		os.Exit(1)
	}
	defer pdfFiles.Close()
	settingsVault, err := integrationconfig.LoadVault(os.Getenv("APP_SETTINGS_ENCRYPTION_KEY"), ".local/integration-settings.key", appConfig.App.IsDevelopment())
	if err != nil {
		slog.Error("Integration encryption key is invalid")
		os.Exit(1)
	}
	integrationEnvironment := map[string]string{}
	for _, definition := range integrationconfig.Definitions {
		integrationEnvironment[definition.Environment] = os.Getenv(definition.Environment)
	}
	integrationSettings := services.NewIntegrationSettingsService(postgres.NewIntegrationSettings(pool), settingsVault, integrationEnvironment, appConfig.App.IsDevelopment())
	integrationSettings.WithProbes(postgres.NewIntegrationProbes(pool), &checks.Client{CAFile: os.Getenv("MAIL_SMTP_CA_FILE"), AppURL: appConfig.App.URL, Development: appConfig.App.IsDevelopment(), Fixture: os.Getenv("DOA_INTEGRATION_PROBE_FIXTURE") == "1", FixtureURL: os.Getenv("INTEGRATION_PROBE_FIXTURE_URL")})
	pdfs := services.NewCampaignPDFService(postgres.NewCampaignPDFs(pool), &storage.CampaignLocalRenderer{Files: &storage.DocumentLocal{FlightLocal: contractFiles}, Maps: &storage.GoogleCampaignMap{Settings: integrationSettings, Key: os.Getenv("CAMPAIGN_STATIC_MAP_KEY")}}, pdfFiles)
	imageRepair := services.NewImageRepairService(postgres.NewImageRepair(pool), &storage.DocumentLocal{FlightLocal: contractFiles}).WithProcessor(&storage.InventoryImageProcessor{Settings: integrationSettings, SignalURL: os.Getenv("IMAGE_SIGNAL_URL"), GeminiKey: os.Getenv("IMAGE_GEMINI_KEY"), GeminiModel: os.Getenv("IMAGE_GEMINI_MODEL"), StreetViewKey: os.Getenv("IMAGE_STREETVIEW_KEY")})
	go imageRepair.RunPreviews(context.Background())
	activity := services.NewActivityService(postgres.NewActivity(pool), activityFiles)
	gridRoot := os.Getenv("GRID_ASSET_ROOT")
	if gridRoot == "" {
		gridRoot = ".local/grids"
	}
	gridFiles, err := storage.NewFlightLocal(gridRoot, activityFiles)
	if err != nil {
		slog.Error("Grid storage could not be opened", "error", err)
		os.Exit(1)
	}
	defer gridFiles.Close()
	grids := services.NewCampaignGridService(postgres.NewCampaignGrid(pool), &storage.GridWorkbook{}, &storage.GridLocal{FlightLocal: gridFiles}).WithAdvisor(&storage.HTTPGridAdvisor{URL: os.Getenv("GRID_ADVISOR_URL"), Key: os.Getenv("GRID_ADVISOR_KEY")})
	downloadRoot := os.Getenv("CAMPAIGN_DOWNLOAD_ROOT")
	if downloadRoot == "" {
		downloadRoot = ".local/downloads"
	}
	downloadFiles, err := storage.NewDownloadLocal(downloadRoot)
	if err != nil {
		slog.Error("Download storage unavailable", "error", err)
		os.Exit(1)
	}
	defer downloadFiles.Close()
	downloads := services.NewCampaignDownloadService(postgres.NewCampaignDownloads(pool), &storage.DocumentLocal{FlightLocal: contractFiles}, downloadFiles, &storage.DownloadSpecs{Files: downloadFiles}, &storage.CampaignLocalRenderer{Files: &storage.DownloadDocuments{Store: downloadFiles}, Maps: &storage.GoogleCampaignMap{Settings: integrationSettings, Key: os.Getenv("CAMPAIGN_STATIC_MAP_KEY")}}).WithProductionPhone(os.Getenv("DOA_PRODUCTION_PHONE"))
	productionPrinterID, _ := strconv.ParseInt(os.Getenv("PRODUCTION_BRIDGE_PRINTER_ID"), 10, 64)
	plannerService := services.NewPlannerService(postgres.NewPlanner(pool), &boardsignal.ConfiguredClient{Settings: integrationSettings}, services.NewGeographyService(postgres.NewGeography(pool))).WithGemini(&gemini.Client{Settings: integrationSettings, BaseURL: os.Getenv("DOA_GEMINI_BASE_URL")})
	financialService := services.NewFinancialService(postgres.NewFinancial(pool), &storage.DocumentLocal{FlightLocal: contractFiles})
	quickbooksService := services.NewQuickBooksService(postgres.NewQuickBooks(pool), integrationSettings, settingsVault, quickbooks.NewClient(), financialService, appConfig.App.URL)
	issuanceService := services.NewIssuanceService(postgres.NewIssuance(pool), services.NewQuickBooksIssuanceGateway(quickbooksService))
	geocodingService := services.NewGeocodingService(postgres.NewGeocoding(pool), &geocodio.Client{Settings: integrationSettings, BaseURL: os.Getenv("GEOCODING_FIXTURE_URL")})
	smtpGateway := &confirmationsmtp.Client{CAFile: os.Getenv("MAIL_SMTP_CA_FILE"), Settings: integrationSettings, Development: appConfig.App.IsDevelopment(), AppURL: appConfig.App.URL}
	mailGateway := &sendgrid.Client{Settings: integrationSettings, SMTP: smtpGateway, BaseURL: os.Getenv("SENDGRID_FIXTURE_URL"), Fixture: os.Getenv("DOA_SENDGRID_FIXTURE") == "1"}
	confirmationMail := services.NewMailDeliveryService(postgres.NewMailDelivery(pool), mailGateway).WithCoordination(postgres.NewMailDelivery(pool)).WithAttachments(services.NewMailAttachmentsService(postgres.NewMailAttachments(pool), &storage.DocumentLocal{FlightLocal: contractFiles}, services.NewDocumentService(postgres.NewDocuments(pool), &storage.DocumentLocal{FlightLocal: contractFiles})))
	archiveAssets := services.NewArchiveAssetsService(postgres.NewArchiveAssets(pool), integrationSettings, &storage.DocumentLocal{FlightLocal: contractFiles}, &storage.ArchiveCopy{Files: &storage.DocumentLocal{FlightLocal: contractFiles}})
	mailOperations := services.NewMailOperationsService(postgres.NewMailOperations(pool), integrationSettings, mailGateway, appConfig.App.URL)
	server := &http.Server{Addr: ":" + strconv.Itoa(appConfig.App.Port), Handler: routes.RegisterRouter(appRoutes.NewAppRouter(accounts, directory, campaigns, services.NewCRMService(postgres.NewCRM(pool)), activity, services.NewVendorService(postgres.NewVendors(pool), accounts, appConfig.App.URL), services.NewRFPService(postgres.NewRFPs(pool)), services.NewNoteService(postgres.NewNotes(pool)), services.NewCampaignContactService(postgres.NewCampaignContacts(pool))).WithMailOperations(mailOperations).WithArchiveAssets(archiveAssets).WithProposalMail(services.NewProposalMailService(postgres.NewProposalMail(pool))).WithConfirmationMail(confirmationMail).WithConfirmations(services.NewConfirmationService(postgres.NewConfirmations(pool))).WithCommercial(services.NewCommercialService(postgres.NewCommercials(pool))).WithIntegrationSettings(integrationSettings).WithPlanner(plannerService).WithQuickBooks(quickbooksService).WithFinancial(financialService).WithIssuance(issuanceService).WithBillingPreparation(services.NewBillingPreparationService(postgres.NewBillingPreparation(pool))).WithGeocoding(geocodingService).WithLocations(services.NewLocationsService(postgres.NewLocations(pool), &storage.DocumentLocal{FlightLocal: contractFiles}, &storage.LocationsWorkbook{})).WithProximity(services.NewProximityService(postgres.NewProximity(pool))).WithPurchaseHistory(services.NewPurchaseHistoryService(postgres.NewPurchaseHistory(pool))).WithGeography(services.NewGeographyService(postgres.NewGeography(pool))).WithCampaignMap(services.NewCampaignMapService(postgres.NewCampaignMap(pool))).WithBilling(services.NewCampaignBillingService(postgres.NewCampaignBilling(pool))).WithAudit(services.NewAuditService(postgres.NewAudit(pool))).WithFlights(services.NewFlightService(postgres.NewFlights(pool)), flightFiles).WithContracts(services.NewContractService(postgres.NewContracts(pool)).WithFiles(contractFiles), contractFiles, &storage.ContractLocalPDF{}).WithContractWorkbook(&storage.ContractLocalWorkbook{}).WithDocuments(services.NewDocumentService(postgres.NewDocuments(pool), &storage.DocumentLocal{FlightLocal: contractFiles})).WithDocumentLibrary(services.NewDocumentLibraryService(postgres.NewDocumentLibrary(pool), &storage.DocumentLocal{FlightLocal: contractFiles})).WithVendorNotes(services.NewVendorNoteService(postgres.NewVendorNotes(pool))).WithRFPCoverage(services.NewRFPCoverageService(postgres.NewRFPCoverage(pool))).WithCampaignPDFs(pdfs).WithMedia(services.NewCampaignMediaService(postgres.NewCampaignMedia(pool))).WithImageRepair(imageRepair).WithGrids(grids).WithDownloads(downloads).WithProduction(services.NewCampaignProductionService(postgres.NewProduction(pool), &storage.ProductionBridge{URL: os.Getenv("PRODUCTION_BRIDGE_URL"), Key: os.Getenv("PRODUCTION_BRIDGE_KEY"), PrinterID: productionPrinterID}))), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go confirmationMail.Run(ctx)
	go archiveAssets.Run(ctx)
	go geocodingService.Run(ctx)
	go plannerService.Run(ctx)
	go quickbooksService.Run(ctx)
	go issuanceService.Run(ctx)
	go pdfs.Run(ctx)
	go grids.Run(ctx)
	go downloads.Run(ctx)
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			slog.Error("HTTP shutdown failed", "error", err)
		}
	}()
	slog.Info("DOA Manager listening", "address", server.Addr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("HTTP server stopped", "error", err)
		os.Exit(1)
	}
	<-shutdownDone
}
