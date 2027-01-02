import {test,expect} from '@playwright/test';

test('real-data CRM editing, stale forms, audit, deletion and restore',async({page,context})=>{
 test.setTimeout(60000);
 test.skip(process.env.DOA_ALLOW_CRM_MUTATIONS!=='1','Mutations run only through the disposable real-data verification harness');
 const email=process.env.DOA_BROWSER_STAFF_EMAIL!,password=process.env.DOA_BROWSER_STAFF_PASSWORD!;
 const companyID=Number(process.env.DOA_REAL_AGENCY_ID),contactID=Number(process.env.DOA_REAL_CONTACT_ID),campaignID=Number(process.env.DOA_REAL_CAMPAIGN_ID);
 expect(companyID).toBeGreaterThan(0);expect(contactID).toBeGreaterThan(0);
 await page.setViewportSize({width:1440,height:1050});
 await page.goto('/auth/login');await page.getByLabel('Email address',{exact:true}).fill(email);await page.getByLabel('Password',{exact:true}).fill(password);await page.getByRole('button',{name:'Sign in',exact:true}).click();await page.waitForURL('**/dashboard');
 let response=await context.request.get(`/api/v1/companies/${companyID}`);expect(response.status()).toBe(200);const original=(await response.json()).data;
 await page.goto(`/companies/${companyID}`);await page.getByRole('link',{name:'Edit profile',exact:true}).click();
 await expect(page.getByRole('heading',{name:'Edit profile',exact:true})).toBeVisible();await expect(page.getByLabel('Company name',{exact:true})).toHaveValue(original.name);
 await page.screenshot({path:'tmp/browser-tests/company-edit.png',fullPage:false});
 const csrf=await page.locator('#main input[name="csrf_token"]').inputValue();
 // Both transports reject fields outside the profile command; there is no mass assignment.
 response=await context.request.patch(`/api/v1/companies/${companyID}`,{headers:{'X-CSRF-Token':csrf},data:{revision:original.revision,status:2}});expect(response.status()).toBe(400);
 response=await context.request.patch(`/api/v1/companies/${companyID}`,{data:{revision:original.revision,name:'forbidden without csrf'}});expect(response.status()).toBe(403);
 await page.getByLabel('Billing city',{exact:true}).fill((original.billing_city+' [browser]').trim());await page.getByLabel('Company name',{exact:true}).fill(original.name+' [browser verification]');await page.getByRole('button',{name:'Save changes',exact:true}).click();await page.waitForURL(`**/companies/${companyID}`);
 await expect(page.getByRole('status')).toHaveText('Profile saved.');
 response=await context.request.get(`/api/v1/companies/${companyID}`);const saved=(await response.json()).data;expect(saved.name).toBe(original.name+' [browser verification]');expect(saved.revision).toBe(original.revision+1);expect(saved.billing_city).toBe((original.billing_city+' [browser]').trim());expect(saved.city).toBe(original.city);expect(saved.internal_note).toBe(original.internal_note);
 response=await context.request.get(`/api/v1/campaigns/${campaignID}`);expect((await response.json()).data.campaign.agency_name).toBe(saved.name);
 await page.getByRole('link',{name:'Change history',exact:true}).click();await expect(page.getByText('Profile updated',{exact:true}).first()).toBeVisible();
 await page.screenshot({path:'tmp/browser-tests/crm-history.png',fullPage:false});
 // Two browser forms captured at one revision cannot overwrite each other.
 await page.goto(`/companies/${companyID}/edit`);const stale=await context.newPage();await stale.goto(`/companies/${companyID}/edit`);
 await page.getByLabel('Phone',{exact:true}).fill(original.phone+' #browser');await page.getByRole('button',{name:'Save changes',exact:true}).click();await page.waitForURL(`**/companies/${companyID}`);
 await stale.getByLabel('Company name',{exact:true}).fill('Stale overwrite');const denied=stale.waitForResponse(r=>r.url().endsWith(`/companies/${companyID}/edit`)&&r.request().method()==='POST');await stale.getByRole('button',{name:'Save changes',exact:true}).click();expect((await denied).status()).toBe(409);
 await expect(stale.getByRole('alert')).toContainText('This record changed');await expect(stale.getByLabel('Company name',{exact:true})).toHaveValue('Stale overwrite');await stale.close();
 // Invalid new values retain form input and leave the row untouched.
 await page.goto(`/contacts/${contactID}/edit`);response=await context.request.get(`/api/v1/contacts/${contactID}`);let contact=(await response.json()).data;
 await page.getByRole("checkbox",{name:"Billing",exact:true}).setChecked(!contact.responsibilities.billing);await page.getByRole("button",{name:"Save changes",exact:true}).click();await page.waitForURL(`**/contacts/${contactID}`);
 response=await context.request.get(`/api/v1/contacts/${contactID}`);const roleContact=(await response.json()).data;expect(roleContact.responsibilities.billing).toBe(!contact.responsibilities.billing);contact=roleContact;await page.goto(`/contacts/${contactID}/edit`);
 await page.getByLabel('Delivery email',{exact:true}).fill('invalid new email');const invalid=page.waitForResponse(r=>r.url().endsWith(`/contacts/${contactID}/edit`)&&r.request().method()==='POST');await page.getByRole('button',{name:'Save changes',exact:true}).click();expect((await invalid).status()).toBe(422);await expect(page.getByLabel('Delivery email',{exact:true})).toHaveValue('invalid new email');
 response=await context.request.get(`/api/v1/contacts/${contactID}`);expect((await response.json()).data.revision).toBe(contact.revision);
 await page.goto(`/contacts/${contactID}`);await page.getByText('Record management',{exact:true}).click();await page.getByRole('button',{name:'Delete record',exact:true}).click();await page.waitForURL(`**/contacts/${contactID}`);
 response=await context.request.get(`/api/v1/contacts/${contactID}`);const deleted=(await response.json()).data;expect(deleted.is_deleted).toBe(true);expect(deleted.status).toBe(contact.status);expect(deleted.deleted_at).toBeTruthy();
 await expect(page.getByRole('link',{name:'Edit profile',exact:true})).toHaveCount(0);await page.getByRole('button',{name:'Restore record',exact:true}).click();
 response=await context.request.get(`/api/v1/contacts/${contactID}`);const restored=(await response.json()).data;expect(restored.is_deleted).toBe(false);expect(restored.status).toBe(contact.status);expect(restored.deleted_at).toBeNull();
 await page.goto(`/contacts/${contactID}/edit`);await page.setViewportSize({width:390,height:844});await page.reload();expect(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)).toBe(false);await page.screenshot({path:'tmp/browser-tests/contact-edit-mobile.png',fullPage:false});
 // Restore original company values in the disposable target; history remains.
 response=await context.request.get(`/api/v1/companies/${companyID}`);const current=(await response.json()).data;response=await context.request.patch(`/api/v1/companies/${companyID}`,{headers:{'X-CSRF-Token':csrf},data:{revision:current.revision,name:original.name,phone:original.phone,billing_city:original.billing_city}});expect(response.status()).toBe(200);
 await page.getByRole('button',{name:'Sign out',exact:true}).click();await page.waitForURL('**/auth/login');expect((await context.request.get(`/api/v1/companies/${companyID}/history`)).status()).toBe(401);
});
