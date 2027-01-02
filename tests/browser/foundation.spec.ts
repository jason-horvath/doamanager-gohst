import { test, expect } from "@playwright/test";

test("public index, protected workspace and dedicated sign-in", async ({ page, request }) => {
 const home = await page.goto("/");
 expect(home?.status()).toBe(200);
 await expect(page.getByRole("heading", { name:"Big ideas. Every detail. All together." })).toBeVisible();
 await expect(page.getByAltText("Digital Outdoor Advertising")).toBeVisible();
 expect(await page.locator('script[src*="login"]').count()).toBe(0);
 await page.getByRole("link",{name:"Open your workspace"}).click();
 await expect(page).toHaveURL(/\/auth\/login\?next=/);
 await expect(page.getByRole("heading",{name:"Sign in to your workspace"})).toBeVisible();
 await page.getByRole("button",{name:"Show password",exact:true}).click();
 await expect(page.getByLabel("Password",{exact:true})).toHaveAttribute("type","text");
 await page.getByRole("button",{name:"Hide password",exact:true}).click();
 await expect(page.getByLabel("Password",{exact:true})).toHaveAttribute("type","password");
 expect((await request.get("/api/v1/account",{maxRedirects:0})).status()).toBe(401);
 expect((await request.get("/auth/register",{maxRedirects:0})).status()).toBe(404);
 await page.screenshot({path:"tmp/browser-tests/login.png",fullPage:true});
});

test("public page fits a narrow screen and keeps its sign-in link", async ({ page }) => {
 await page.setViewportSize({width:390,height:844});
 await page.goto("/");
 await expect(page.getByRole("link",{name:"Sign in",exact:false})).toBeVisible();
 const overflow=await page.evaluate(()=>document.documentElement.scrollWidth>window.innerWidth);
 expect(overflow).toBe(false);
 await page.screenshot({path:"tmp/browser-tests/home-mobile.png",fullPage:true});
});

test("desktop landing is rendered with the copied branding", async ({page}) => {
 await page.setViewportSize({width:1440,height:1100});
 await page.goto("/");
 await expect(page.getByRole("heading",{name:"One workspace. A clearer picture."})).toBeVisible();
 const logo=page.getByAltText("Digital Outdoor Advertising");
 await expect(logo).toHaveJSProperty("naturalWidth",2879);
 const heading=page.getByRole("heading",{name:"Big ideas. Every detail. All together."});
 await expect(heading).toHaveCSS("font-size","72px");
 await page.screenshot({path:"tmp/browser-tests/home-desktop.png",fullPage:true});
});
