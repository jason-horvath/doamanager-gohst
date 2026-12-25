import { defineConfig } from "vite";
import liveReload from "vite-plugin-live-reload";
import dotenv from "dotenv";
dotenv.config();

export default defineConfig(({ command }) => ({
 publicDir: "public",
 base: command === "build" ? "/static/dist/" : "/",
 // Go emits this signal only after the replacement server is ready.
 plugins: [liveReload(["./.gohst-reload"], { alwaysReload:true })],
 build: {
  outDir: process.env.APP_DIST_PATH || "static/dist",
  emptyOutDir: true,
  manifest: true,
  copyPublicDir: false,
  rollupOptions: {
   input: {mailCoordination: "assets/js/pages/mail-coordination.ts",mailAttachments: "assets/js/pages/mail-attachments.ts",
      emailOperations:"assets/js/pages/email-operations.ts",proposalMail:"assets/js/pages/proposal-mail.ts",confirmationMail:"assets/js/pages/confirmation-mail.ts",confirmations:"assets/js/pages/confirmations.ts",commercial:"assets/js/pages/commercial.ts",campaignFormats:"assets/js/pages/campaign-formats.ts",geocoding:"assets/js/pages/geocoding.ts",locations:"assets/js/pages/locations.ts",proximity:"assets/js/pages/proximity.ts",issuance:"assets/js/pages/issuance.ts",billingPreparation:"assets/js/pages/billing-preparation.ts",quickbooks:"assets/js/pages/quickbooks.ts",financial:"assets/js/pages/financial.ts",purchaseHistory:"assets/js/pages/purchase-history.ts",integrationSettings:"assets/js/pages/integration-settings.ts",planner:"assets/js/pages/planner.ts",campaignMap:"assets/js/pages/campaign-map.ts", documentLibraryForm:"assets/js/pages/document-library-form.ts", campaignBilling:"assets/js/pages/campaign-billing.ts", documentLibrary:"assets/js/pages/document-library.ts", campaignProduction:"assets/js/pages/campaign-production.ts", campaignDownloads:"assets/js/pages/campaign-downloads.ts",downloadsStatus:"assets/js/components/downloads-status.ts",campaignGrid:"assets/js/pages/campaign-grid.ts", imageRepair:"assets/js/pages/image-repair.ts", campaignMedia:"assets/js/pages/campaign-media.ts", campaignPDF:"assets/js/pages/campaign-pdf.ts", rfpCoverage:"assets/js/pages/rfp-coverage.ts",uploadArea:"assets/js/components/upload-area.ts",style: "assets/css/entry.css", login: "assets/js/pages/login.ts", richEdit: "assets/js/pages/rich-edit.ts", contactDrawer: "assets/js/pages/contact-drawer.ts", campaignContacts:"assets/js/pages/campaign-contacts.ts",campaignDocuments:"assets/js/pages/campaign-documents.ts",campaignFlights:"assets/js/pages/campaign-flights.ts", portalRFP:"assets/js/pages/portal-rfp.ts", activity:"assets/js/pages/activity.ts", notifications:"assets/js/components/notifications.ts" },
   output: {entryFileNames:"js/[name].[hash].js",chunkFileNames:"js/[name].[hash].js",assetFileNames:"assets/[name].[hash][extname]"},
  },
 },
 server: { host:process.env.VITE_HOST || (process.env.VITE_ORIGIN ? new URL(process.env.VITE_ORIGIN).hostname.replace(/^\[|\]$/g, "") : "127.0.0.1"), watch:{ignored:["**/.local/**","**/tmp/**","**/*_templ.go"]},fs:{deny:[".env",".env.*","**/.git/**","**/.local/**","**/tmp/**","**/output/**","**/*.{crt,pem}"]}, port:Number(process.env.VITE_PORT || 5173), strictPort:true, cors:{origin:process.env.APP_URL || "http://localhost:3030"} },
}));
