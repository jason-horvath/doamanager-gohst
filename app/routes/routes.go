package routes

import (
	"gohst/app/controllers"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"gohst/internal/middleware"
	"net/http"
)

type AppRouter struct {
	mailOperations   *services.MailOperationsService
	archiveAssets    *services.ArchiveAssetsService
	proposalMail     *services.ProposalMailService
	confirmationMail *services.ConfirmationMailService
	confirmations    *services.ConfirmationService
	commercial       *services.CommercialService
	geocoding        *services.GeocodingService
	locations        *services.LocationsService
	proximity        *services.ProximityService
	issuance         *services.IssuanceService
	preparation      *services.BillingPreparationService
	quickbooks       *services.QuickBooksService
	financial        *services.FinancialService
	purchases        *services.PurchaseHistoryService
	integrations     *services.IntegrationSettingsService
	planner          *services.PlannerService
	geography        *services.GeographyService
	maps             *services.CampaignMapService
	billing          *services.CampaignBillingService
	documentLibrary  *services.DocumentLibraryService
	audit            *services.AuditService
	production       *services.CampaignProductionService
	downloads        *services.CampaignDownloadService
	grids            *services.CampaignGridService
	images           *services.ImageRepairService
	media            *services.CampaignMediaService
	campaignPDFs     *services.CampaignPDFService
	coverage         *services.RFPCoverageService
	vendorNotes      *services.VendorNoteService
	documents        *services.DocumentService
	accounts         *services.AccountService
	directory        *services.DirectoryService
	campaigns        *services.CampaignService
	crm              *services.CRMService
	activity         *services.ActivityService
	vendors          *services.VendorService
	rfps             *services.RFPService
	notes            *services.NoteService
	contacts         *services.CampaignContactService
	flights          *services.FlightService
	flightFiles      services.FlightFiles
	contracts        *services.ContractService
	contractFiles    services.ContractFiles
	contractPDF      services.ContractPDF
	contractWorkbook services.ContractWorkbook
}

func NewAppRouter(accounts *services.AccountService, directory *services.DirectoryService, campaigns *services.CampaignService, crm *services.CRMService, activity *services.ActivityService, vendors *services.VendorService, rfpService *services.RFPService, notes *services.NoteService, contacts *services.CampaignContactService) *AppRouter {
	r := &AppRouter{accounts: accounts, directory: directory, campaigns: campaigns, crm: crm, activity: activity, vendors: vendors, rfps: rfpService, notes: notes, contacts: contacts}
	return r
}
func (r *AppRouter) WithFlights(s *services.FlightService, files services.FlightFiles) *AppRouter {
	r.flights = s
	r.flightFiles = files
	return r
}
func (r *AppRouter) WithContracts(s *services.ContractService, f services.ContractFiles, p services.ContractPDF) *AppRouter {
	r.contracts = s
	r.contractFiles = f
	r.contractPDF = p
	return r
}
func (r *AppRouter) WithContractWorkbook(b services.ContractWorkbook) *AppRouter {
	r.contractWorkbook = b
	return r
}
func (r *AppRouter) WithDocuments(d *services.DocumentService) *AppRouter { r.documents = d; return r }
func (r *AppRouter) WithVendorNotes(s *services.VendorNoteService) *AppRouter {
	r.vendorNotes = s
	return r
}
func (r *AppRouter) WithRFPCoverage(s *services.RFPCoverageService) *AppRouter {
	r.coverage = s
	return r
}
func (r *AppRouter) WithCampaignPDFs(s *services.CampaignPDFService) *AppRouter {
	r.campaignPDFs = s
	return r
}
func (r *AppRouter) WithMedia(s *services.CampaignMediaService) *AppRouter { r.media = s; return r }
func (r *AppRouter) WithImageRepair(s *services.ImageRepairService) *AppRouter {
	r.images = s
	return r
}
func (r *AppRouter) WithGrids(s *services.CampaignGridService) *AppRouter { r.grids = s; return r }
func (r *AppRouter) WithDownloads(s *services.CampaignDownloadService) *AppRouter {
	r.downloads = s
	return r
}
func (r *AppRouter) WithProduction(s *services.CampaignProductionService) *AppRouter {
	r.production = s
	return r
}
func (r *AppRouter) WithAudit(s *services.AuditService) *AppRouter { r.audit = s; return r }
func (r *AppRouter) WithDocumentLibrary(s *services.DocumentLibraryService) *AppRouter {
	r.documentLibrary = s
	return r
}
func (r *AppRouter) WithBilling(s *services.CampaignBillingService) *AppRouter {
	r.billing = s
	return r
}
func (r *AppRouter) WithCampaignMap(s *services.CampaignMapService) *AppRouter { r.maps = s; return r }
func (r *AppRouter) WithGeography(s *services.GeographyService) *AppRouter     { r.geography = s; return r }
func (r *AppRouter) WithPlanner(s *services.PlannerService) *AppRouter         { r.planner = s; return r }
func (r *AppRouter) WithIntegrationSettings(s *services.IntegrationSettingsService) *AppRouter {
	r.integrations = s
	return r
}
func (r *AppRouter) WithPurchaseHistory(s *services.PurchaseHistoryService) *AppRouter {
	r.purchases = s
	return r
}
func (r *AppRouter) WithQuickBooks(q *services.QuickBooksService) *AppRouter {
	r.quickbooks = q
	return r
}
func (r *AppRouter) WithFinancial(f *services.FinancialService) *AppRouter { r.financial = f; return r }
func (r *AppRouter) WithBillingPreparation(s *services.BillingPreparationService) *AppRouter {
	r.preparation = s
	return r
}
func (r *AppRouter) WithIssuance(s *services.IssuanceService) *AppRouter   { r.issuance = s; return r }
func (r *AppRouter) WithProximity(s *services.ProximityService) *AppRouter { r.proximity = s; return r }
func (r *AppRouter) WithConfirmations(s *services.ConfirmationService) *AppRouter {
	r.confirmations = s
	return r
}
func (r *AppRouter) WithCommercial(c *services.CommercialService) *AppRouter {
	r.commercial = c
	return r
}
func (r *AppRouter) WithLocations(s *services.LocationsService) *AppRouter { r.locations = s; return r }
func (r *AppRouter) WithGeocoding(s *services.GeocodingService) *AppRouter { r.geocoding = s; return r }
func (r *AppRouter) SetupRoutes() http.Handler {
	mux := http.NewServeMux()
	if r.geocoding != nil {
		h := controllers.NewGeocodingController(r.accounts, r.geocoding).RegisterRoutes()
		for _, p := range []string{"", "/api/v1"} {
			base := p + "/campaigns/{id}/locations/geocoding"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.locations != nil {
		h := controllers.NewLocationsController(r.accounts, r.locations).RegisterRoutes()
		for _, p := range []string{"", "/api/v1"} {
			base := p + "/campaigns/{id}/locations"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.proximity != nil {
		h := controllers.NewProximityController(r.accounts, r.proximity).RegisterRoutes()
		for _, p := range []string{"", "/api/v1"} {
			base := p + "/campaigns/{id}/proximity"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.issuance != nil {
		h := controllers.NewIssuanceController(r.accounts, r.issuance).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/issuance"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.preparation != nil {
		h := controllers.NewBillingPreparationController(r.accounts, r.preparation).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/billing-preparation"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.quickbooks != nil {
		h := controllers.NewQuickBooksController(r.accounts, r.quickbooks).RegisterRoutes()
		mux.Handle("/integrations/quickbooks/callback", h)
		for _, p := range []string{"", "/api/v1"} {
			mux.Handle(p+"/admin/quickbooks", h)
			mux.Handle(p+"/admin/quickbooks/", h)
			mux.Handle(p+"/campaigns/{id}/reconciliation/quickbooks", h)
			mux.Handle(p+"/campaigns/{id}/reconciliation/quickbooks/", h)
		}
	}
	if r.financial != nil {
		h := controllers.NewFinancialController(r.accounts, r.financial).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/reconciliation"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
			mux.Handle(prefix+"/finance/reconciliation", h)
			mux.Handle(prefix+"/finance/reconciliation/", h)
		}
	}
	if r.purchases != nil {
		h := controllers.NewPurchaseHistoryController(r.accounts, r.purchases).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/purchase-history"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.integrations != nil {
		h := controllers.NewIntegrationSettingsController(r.accounts, r.integrations).RegisterRoutes()
		mux.Handle("/admin/integrations", h)
		mux.Handle("/admin/integrations/", h)
		mux.Handle("/api/v1/admin/integrations", h)
		mux.Handle("/api/v1/admin/integrations/", h)
	}
	if r.planner != nil {
		h := controllers.NewPlannerController(r.accounts, r.planner).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/planner"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.geography != nil {
		h := controllers.NewGeographyController(r.accounts, r.geography).RegisterRoutes()
		base := "/api/v1/campaigns/{id}/geography"
		mux.Handle(base, h)
		mux.Handle(base+"/", h)
	}
	if r.maps != nil {
		h := controllers.NewCampaignMapController(r.accounts, r.maps).RegisterRoutes()
		for _, p := range []string{"", "/api/v1"} {
			base := p + "/campaigns/{id}/map"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.billing != nil {
		h := controllers.NewCampaignBillingController(r.accounts, r.billing).RegisterRoutes()
		for _, p := range []string{"", "/api/v1"} {
			base := p + "/campaigns/{id}/billing-dates"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.documentLibrary != nil {
		h := controllers.NewDocumentLibraryController(r.accounts, r.documentLibrary).RegisterRoutes()
		for _, p := range []string{"", "/api/v1"} {
			mux.Handle(p+"/documents", h)
			mux.Handle(p+"/documents/", h)
			mux.Handle(p+"/companies/{companyID}/documents", h)
			mux.Handle(p+"/inventory/{unitID}/documents", h)
		}
	}
	if r.audit != nil {
		h := controllers.NewAuditController(r.accounts, r.audit).RegisterRoutes()
		for _, p := range []string{"/audit", "/api/v1/audit"} {
			mux.Handle(p, h)
			mux.Handle(p+"/", h)
		}
	}
	if r.production != nil {
		h := controllers.NewCampaignProductionController(r.accounts, r.production).RegisterRoutes()
		for _, p := range []string{"", "/api/v1"} {
			base := p + "/campaigns/{id}/production"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}

	if r.downloads != nil {
		h := controllers.NewCampaignDownloadController(r.accounts, r.downloads).RegisterRoutes()
		for _, p := range []string{"", "/api/v1"} {
			for _, base := range []string{p + "/downloads", p + "/campaigns/{id}/downloads"} {
				mux.Handle(base, h)
				mux.Handle(base+"/", h)
			}
		}
	}

	if r.grids != nil {
		h := controllers.NewCampaignGridController(r.accounts, r.grids).RegisterRoutes()
		for _, p := range []string{"", "/api/v1"} {
			base := p + "/campaigns/{id}/grids"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	auth := controllers.NewAuthController(r.accounts)
	account := controllers.NewAccountController(r.accounts)
	directory := controllers.NewDirectoryController(r.accounts, r.directory)
	campaigns := controllers.NewCampaignController(r.accounts, r.campaigns)
	crm := controllers.NewCRMController(r.accounts, r.directory, r.crm)
	pages := controllers.NewPagesController()
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))
	mux.Handle("/brand/", http.StripPrefix("/brand/", http.FileServer(http.Dir("public/brand"))))
	mux.Handle("/auth/", http.StripPrefix("/auth", auth.RegisterRoutes()))
	accountRoutes := account.RegisterRoutes()
	mux.Handle("/account", accountRoutes)
	mux.Handle("/api/v1/account", accountRoutes)
	directoryRoutes := directory.RegisterRoutes()
	mux.Handle("/dashboard", directoryRoutes)
	for _, path := range []string{"/inventory", "/api/v1/inventory"} {
		mux.Handle(path, directoryRoutes)
		mux.Handle(path+"/", directoryRoutes)
	}
	crmRoutes := crm.RegisterRoutes()
	for _, path := range []string{"/companies", "/contacts", "/api/v1/companies", "/api/v1/contacts"} {
		mux.Handle(path, crmRoutes)
		mux.Handle(path+"/", crmRoutes)
	}
	campaignRoutes := campaigns.RegisterRoutes()
	for _, path := range []string{"/campaigns", "/api/v1/campaigns"} {
		mux.Handle(path, campaignRoutes)
		mux.Handle(path+"/", campaignRoutes)
	}
	if r.mailOperations != nil && r.archiveAssets != nil {
		h := controllers.NewMailOperationsController(r.accounts, r.mailOperations, r.archiveAssets).RegisterRoutes()
		for _, p := range []string{"/admin/email", "/api/v1/admin/email"} {
			mux.Handle(p, h)
			mux.Handle(p+"/", h)
		}
		mux.Handle("POST /integrations/sendgrid/events", h)
	}
	if r.proposalMail != nil {
		h := controllers.NewProposalMailController(r.accounts, r.proposalMail).WithArchiveAssets(r.archiveAssets).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/email-queue"
			mux.Handle(base, h)
			mux.Handle(base+"/", h)
		}
	}
	if r.confirmationMail != nil {
		h := controllers.NewConfirmationMailController(r.accounts, r.confirmationMail).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			for _, suffix := range []string{"/confirmations/delivery", "/email-queue/delivery"} {
				base := prefix + "/campaigns/{id}" + suffix
				mux.Handle(base, h)
				mux.Handle(base+"/", h)
			}
		}
	}
	if r.confirmations != nil {
		for _, portal := range []bool{false, true} {
			h := controllers.NewConfirmationController(r.accounts, r.confirmations, r.documents, portal).RegisterRoutes()
			for _, prefix := range []string{"", "/api/v1"} {
				base := prefix + "/campaigns/{id}/confirmations"
				if portal {
					mux.Handle(prefix+"/portal/companies/{companyID}/confirmations", h)
					base = prefix + "/portal/companies/{companyID}/campaigns/{id}/confirmations"
				}
				mux.Handle(base, h)
				mux.Handle(base+"/", h)
			}
		}
	}
	if r.commercial != nil {
		routes := controllers.NewCommercialController(r.accounts, r.commercial).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			for _, path := range []string{"commercial", "lifecycle", "duplicate", "versions"} {
				mux.Handle(prefix+"/campaigns/{id}/"+path, routes)
				mux.Handle(prefix+"/campaigns/{id}/"+path+"/", routes)
			}
		}
	}

	if r.activity != nil {
		activityRoutes := controllers.NewActivityController(r.accounts, r.activity).RegisterRoutes()
		for _, path := range []string{"/activity", "/notifications", "/api/v1/activity", "/api/v1/notifications"} {
			mux.Handle(path, activityRoutes)
			mux.Handle(path+"/", activityRoutes)
		}
		mux.Handle("/campaigns/{id}/activity", activityRoutes)
		mux.Handle("/api/v1/campaigns/{id}/activity", activityRoutes)
	}
	if r.flights != nil {
		flightRoutes := controllers.NewCampaignFlightController(r.accounts, r.flights, r.flightFiles).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			mux.Handle(prefix+"/campaigns/{id}/flights", flightRoutes)
			mux.Handle(prefix+"/campaigns/{id}/flights/", flightRoutes)
			mux.Handle(prefix+"/campaigns/{id}/flight-files/", flightRoutes)
		}
	}
	if r.contracts != nil {
		staff := controllers.NewCampaignContractController(r.accounts, r.contracts, r.contractFiles, r.contractPDF, false).WithWorkbook(r.contractWorkbook).RegisterRoutes()
		portal := controllers.NewCampaignContractController(r.accounts, r.contracts, r.contractFiles, r.contractPDF, true).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			for _, p := range []string{prefix + "/campaigns/{id}/contracts", prefix + "/campaigns/{id}/contracts/"} {
				mux.Handle(p, staff)
			}
			for _, p := range []string{prefix + "/portal/companies/{companyID}/contracts", prefix + "/portal/companies/{companyID}/contracts/"} {
				mux.Handle(p, portal)
			}
		}
	}
	if r.documents != nil {
		staff := controllers.NewCampaignDocumentController(r.accounts, r.documents, false).RegisterRoutes()
		portal := controllers.NewCampaignDocumentController(r.accounts, r.documents, true).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			for _, base := range []string{prefix + "/campaigns/{id}/documents", prefix + "/campaigns/{id}/documents/"} {
				mux.Handle(base, staff)
			}
			for _, base := range []string{prefix + "/portal/companies/{companyID}/campaigns/{id}/documents", prefix + "/portal/companies/{companyID}/campaigns/{id}/documents/"} {
				mux.Handle(base, portal)
			}
		}
	}
	if r.images != nil {
		handler := controllers.NewImageRepairController(r.accounts, r.images).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/image-repair"
			mux.Handle(base, handler)
			mux.Handle(base+"/", handler)
		}
	}
	if r.media != nil {
		handler := controllers.NewCampaignMediaController(r.accounts, r.media).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/media"
			mux.Handle(base, handler)
			mux.Handle(base+"/", handler)
		}
	}
	if r.campaignPDFs != nil {
		handler := controllers.NewCampaignPDFController(r.accounts, r.campaignPDFs).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/pdfs"
			mux.Handle(base, handler)
			mux.Handle(base+"/", handler)
		}
	}
	if r.coverage != nil {
		handler := controllers.NewRFPCoverageController(r.accounts, r.coverage).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			base := prefix + "/campaigns/{id}/rfp/coverage"
			mux.Handle(base, handler)
			mux.Handle(base+"/", handler)
		}
	}
	if r.vendorNotes != nil {
		staff := controllers.NewVendorNoteController(r.accounts, r.vendorNotes, false).RegisterRoutes()
		portal := controllers.NewVendorNoteController(r.accounts, r.vendorNotes, true).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			for _, p := range []string{prefix + "/campaigns/{id}/vendor-notes", prefix + "/campaigns/{id}/vendor-notes/"} {
				mux.Handle(p, staff)
			}
			for _, p := range []string{prefix + "/portal/companies/{companyID}/campaigns/{id}/vendor-notes", prefix + "/portal/companies/{companyID}/campaigns/{id}/vendor-notes/"} {
				mux.Handle(p, portal)
			}
		}
	}
	if r.notes != nil {
		noteRoutes := controllers.NewCampaignNoteController(r.accounts, r.notes).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			mux.Handle(prefix+"/campaigns/{id}/notes", noteRoutes)
			mux.Handle(prefix+"/campaigns/{id}/notes/", noteRoutes)
		}
	}
	if r.contacts != nil {
		contactRoutes := controllers.NewCampaignContactController(r.accounts, r.contacts).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			mux.Handle(prefix+"/campaigns/{id}/contacts", contactRoutes)
			mux.Handle(prefix+"/campaigns/{id}/contacts/", contactRoutes)
		}
	}
	if r.vendors != nil {
		adminRoutes := controllers.NewVendorAccessController(r.accounts, r.vendors, r.directory).RegisterRoutes()
		portalRoutes := controllers.NewPortalController(r.accounts, r.vendors).RegisterRoutes()
		for _, path := range []string{"/vendor-access", "/api/v1/vendor-access"} {
			mux.Handle(path, adminRoutes)
			mux.Handle(path+"/", adminRoutes)
		}
		for _, path := range []string{"/portal", "/api/v1/portal"} {
			mux.Handle(path, portalRoutes)
			mux.Handle(path+"/", portalRoutes)
		}
	}
	if r.rfps != nil {
		staffRFP := controllers.NewRFPController(r.accounts, r.rfps, false).RegisterRoutes()
		portalRFP := controllers.NewRFPController(r.accounts, r.rfps, true).RegisterRoutes()
		for _, prefix := range []string{"", "/api/v1"} {
			mux.Handle(prefix+"/campaigns/{id}/rfp", staffRFP)
			mux.Handle(prefix+"/campaigns/{id}/rfp/", staffRFP)
			mux.Handle(prefix+"/portal/companies/{companyID}/rfps", portalRFP)
			mux.Handle(prefix+"/portal/companies/{companyID}/rfps/", portalRFP)
		}
	}
	mux.Handle("/", pages.RegisterRoutes())
	if r.audit != nil {
		return middleware.Logger(recordaudit.HTTP(mux, r.audit.RecordAction))
	}
	return middleware.Logger(mux)
}

func (r *AppRouter) WithConfirmationMail(s *services.ConfirmationMailService) *AppRouter {
	r.confirmationMail = s
	return r
}

func (r *AppRouter) WithProposalMail(q *services.ProposalMailService) *AppRouter {
	r.proposalMail = q
	return r
}

func (r *AppRouter) WithMailOperations(s *services.MailOperationsService) *AppRouter {
	r.mailOperations = s
	return r
}
func (r *AppRouter) WithArchiveAssets(s *services.ArchiveAssetsService) *AppRouter {
	r.archiveAssets = s
	return r
}
