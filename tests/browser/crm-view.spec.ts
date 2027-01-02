import {test,expect} from '@playwright/test';

test('real company/contact edit forms match the shared read API without changing records',async({page,context})=>{
 const email=process.env.DOA_BROWSER_STAFF_EMAIL,password=process.env.DOA_BROWSER_STAFF_PASSWORD;
 test.skip(!email||!password,'Set development staff credentials for profile form verification');
 await page.setViewportSize({width:1440,height:1050});
 await page.goto('/auth/login');await page.getByLabel('Email address',{exact:true}).fill(email!);await page.getByLabel('Password',{exact:true}).fill(password!);await page.getByRole('button',{name:'Sign in',exact:true}).click();await page.waitForURL('**/dashboard');
 let response=await context.request.get('/api/v1/companies?type_id=3');const companies=(await response.json()).data;expect(companies.items.length).toBeGreaterThan(0);const company=companies.items[0];
 await page.goto(`/companies/${company.id}/edit`);await expect(page.getByLabel('Company name',{exact:true})).toHaveValue(company.name);await expect(page.getByLabel('Email',{exact:true})).toHaveValue(company.email);await expect(page.getByLabel('Address',{exact:true})).toHaveValue(company.address);await expect(page.getByLabel('State',{exact:true})).toHaveValue(String(company.state_id));await expect(page.locator('#main input[name="revision"]')).toHaveValue(String(company.revision));
 await expect(page.getByLabel("Billing city",{exact:true})).toHaveValue(company.billing_city);await expect(page.getByLabel("Billing state",{exact:true})).toHaveValue(String(company.billing_state_id));
 await page.screenshot({path:'tmp/browser-tests/company-profile-desktop.png',fullPage:false});
 response=await context.request.get('/api/v1/contacts');const contact=(await response.json()).data.items[0];expect(contact.id).toBeGreaterThan(0);
 await page.goto(`/contacts/${contact.id}/edit`);await expect(page.getByLabel('First name',{exact:true})).toHaveValue(contact.first_name);await expect(page.getByLabel('Delivery email',{exact:true})).toHaveValue(contact.email);await expect(page.getByLabel('Office phone',{exact:true})).toHaveValue(contact.office_phone);
 await page.setViewportSize({width:390,height:844});await page.reload();expect(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)).toBe(false);await page.screenshot({path:'tmp/browser-tests/contact-profile-mobile.png',fullPage:false});
 await page.getByRole('link',{name:'Cancel',exact:true}).click();await expect(page).toHaveURL(new RegExp(`/contacts/${contact.id}$`));
 response=await context.request.get(`/api/v1/contacts/${contact.id}`);expect((await response.json()).data.revision).toBe(contact.revision);
 await page.getByRole('button',{name:'Sign out',exact:true}).click();await page.waitForURL('**/auth/login');
});
