import { defineConfig } from "@playwright/test";
export default defineConfig({
 testDir:"tests/browser",
 workers:1,
 reporter:"list",
 outputDir:process.env.DOA_GEOCODING_BROWSER==='1'?'tmp/browser-geocoding-tests':process.env.DOA_LOCATIONS_BROWSER==='1'?'tmp/browser-locations-tests':process.env.DOA_PROXIMITY_BROWSER==='1'?'tmp/browser-proximity-tests':process.env.DOA_ISSUANCE_BROWSER==='1'?'tmp/browser-issuance-tests':process.env.DOA_PREPARATION_BROWSER==='1'?'tmp/browser-preparation-tests':process.env.DOA_FINANCIAL_BROWSER==='1'?'tmp/browser-financial-tests':process.env.DOA_PLANNER_BROWSER==='1'?'tmp/browser-planner-tests':process.env.DOA_GEOGRAPHY_BROWSER==='1'?'tmp/browser-geography-tests':'tmp/browser-tests',
 use:{baseURL:process.env.PLAYWRIGHT_BASE_URL || "http://localhost:3030",channel:"chrome",headless:true},
});
