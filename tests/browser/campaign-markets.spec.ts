import {test,expect} from '@playwright/test';
test('real campaign markets and summary details agree with API and keep board filtering scoped',async({page,context})=>{
 const email=process.env.DOA_BROWSER_STAFF_EMAIL,password=process.env.DOA_BROWSER_STAFF_PASSWORD;
 test.skip(!email||!password,'Set staff credentials for real market verification');
 const id=Number(process.env.DOA_REAL_CAMPAIGN_ID||'28536');
 await page.setViewportSize({width:1440,height:1050});await page.goto('/auth/login');await page.getByLabel('Email address',{exact:true}).fill(email!);await page.getByLabel('Password',{exact:true}).fill(password!);await page.getByRole('button',{name:'Sign in',exact:true}).click();await page.waitForURL('**/dashboard');
 let response=await context.request.get(`/api/v1/campaigns/${id}/markets`);expect(response.status()).toBe(200);const w=(await response.json()).data;expect(w.market_requests_available).toBe(true);expect(w.markets.total).toBeGreaterThan(0);
 await page.goto(`/campaigns/${id}`);await expect(page.getByRole('heading',{name:'Markets and boards',exact:true})).toBeVisible();await expect(page.getByRole('heading',{name:'Internal information',exact:true})).toBeVisible();
 await page.screenshot({path:'tmp/browser-tests/campaign-market-overview.png',fullPage:false});
 await page.getByRole('navigation',{name:'Campaign sections'}).getByRole('link',{name:'Markets',exact:true}).click();await expect(page.getByRole('heading',{name:'Markets',exact:true})).toBeVisible();
 expect(await page.locator('article[data-market-id]').count()).toBe(w.markets.items.length);
 for(const market of w.markets.items){const card=page.locator(`article[data-market-id="${market.id}"]`);await expect(card.getByRole('heading')).toHaveText(market.name|| (market.id>0?`Unknown market #${market.id}`:'Unassigned market'));}
 await page.screenshot({path:'tmp/browser-tests/campaign-markets-desktop.png',fullPage:false});
 const chosen=w.markets.items.find((m:any)=>m.selected>0);expect(chosen).toBeTruthy();
 await page.locator(`article[data-market-id="${chosen.id}"]`).getByRole('link',{name:'View boards',exact:false}).click();await expect(page).toHaveURL(new RegExp(`market_id=${chosen.id}`));
 response=await context.request.get(`/api/v1/campaigns/${id}/media?market_id=${chosen.id}`);const scoped=(await response.json()).data;expect(scoped.media.total).toBe(chosen.selected);expect(scoped.market_scope.id).toBe(chosen.id);await expect(page.getByLabel('Market',{exact:true})).toHaveValue(String(chosen.id));
 await page.getByLabel('Entries',{exact:true}).selectOption('all');await page.getByRole('button',{name:'Apply filters',exact:true}).click();await expect(page).toHaveURL(new RegExp(`market_id=${chosen.id}`));
 response=await context.request.get(`/api/v1/campaigns/${id}/media?market_id=${chosen.id}&state=all`);expect((await response.json()).data.media.total).toBe(chosen.total);
 expect((await context.request.get(`/api/v1/campaigns/${id}/media?market_id=-1`)).status()).toBe(400);expect((await context.request.get(`/api/v1/campaigns/${id}/flights?market_id=${chosen.id}`)).status()).toBe(400);
 response=await context.request.get(`/api/v1/campaigns/${id}/media?market_id=0`);expect(response.status()).toBe(200);
 await page.goto(`/campaigns/${id}/markets`);await page.setViewportSize({width:390,height:844});await page.reload();expect(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)).toBe(false);await page.screenshot({path:'tmp/browser-tests/campaign-markets-mobile.png',fullPage:false});
 await page.getByRole('button',{name:'Sign out',exact:true}).click();await page.waitForURL('**/auth/login');expect((await context.request.get(`/api/v1/campaigns/${id}/markets`)).status()).toBe(401);
});
