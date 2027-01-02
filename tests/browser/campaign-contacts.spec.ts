import {test,expect,Page} from '@playwright/test';
async function login(page:Page){
 await page.goto('/auth/login');await page.getByLabel('Email address',{exact:true}).fill(process.env.DOA_BROWSER_STAFF_EMAIL!);await page.getByLabel('Password',{exact:true}).fill(process.env.DOA_BROWSER_STAFF_PASSWORD!);await page.getByRole('button',{name:'Sign in',exact:true}).click();await page.waitForURL('**/dashboard');
}
test('complete campaign contact selection, defaults, filtering, conflicts, creation and mobile UI',async({page,context})=>{
 test.skip(process.env.DOA_ALLOW_CONTACT_MUTATIONS!=='1','Run the disposable campaign Contacts harness');test.setTimeout(120000);
 page.on('dialog',d=>d.accept());
 const campaign=process.env.DOA_RFP_CAMPAIGN!,company=Number(process.env.DOA_RFP_COMPANY!),contact=Number(process.env.DOA_RFP_CONTACT!);
 const base=`/campaigns/${campaign}/contacts`,api=`/api/v1${base}`;
 expect((await context.request.get(api)).status()).toBe(401);await login(page);
 const staff=(await(await context.request.get(`/api/v1/campaigns/${campaign}/rfp/vendors/${company}`)).json()).data;
 const path=base+'?scope=assigned&q='+encodeURIComponent(staff.company_name);
 const current=(await(await context.request.get('/api/v1'+path)).json()).data;
 const vendor=current.vendors.find((v:any)=>v.id===company),chosen=vendor.contacts.find((c:any)=>c.id===contact);
 expect(chosen).toBeTruthy();await page.setViewportSize({width:1440,height:1050});await page.goto(path);
 const row=page.locator(`[data-campaign-contact="${contact}"]`);
 await expect(row).toBeVisible();await expect(page.getByRole('heading',{name:'Contacts',exact:true})).toBeVisible();
 expect(await page.locator('script[src*="richEdit"],script[src*="rich-edit"]').count()).toBe(0);
 const csrf=await page.locator('[data-campaign-contact-form] input[name="csrf_token"]').inputValue();
 const partial=await context.request.patch(api,{headers:{'X-CSRF-Token':csrf},data:{items:[{contact_id:contact,revision:chosen.revision,roles:{availability:true}}]}});expect(partial.status()).toBe(400);
 const unchanged=await context.request.patch(api,{headers:{'X-CSRF-Token':csrf},data:{items:[{contact_id:contact,revision:chosen.revision,roles:chosen.roles}]}});expect(unchanged.status()).toBe(200);expect((await unchanged.json()).data[0].revision).toBe(chosen.revision);

 await page.getByRole('button',{name:'Use contact defaults',exact:true}).click();
 for(const key of ['availability','production','contracts','pop'])expect(await row.locator(`[data-campaign-role="${key}"]`).isChecked()).toBe(chosen.contact_defaults[key]);
 await page.getByRole('button',{name:'Use vendor defaults',exact:true}).click();
 for(const key of ['availability','production','contracts','pop'])expect(await row.locator(`[data-campaign-role="${key}"]`).isChecked()).toBe(chosen.defaults[key]);
 // Staging defaults does not write. Reload the unmodified persisted choices.
 expect((await(await context.request.get('/api/v1'+path)).json()).data.vendors.find((v:any)=>v.id===company).contacts.find((c:any)=>c.id===contact).roles).toEqual(chosen.roles);
 await page.reload();
 await row.locator('[data-campaign-role="production"]').setChecked(!chosen.roles.production);
 await page.getByRole('checkbox',{name:'Availability contacts on this page',exact:true}).check();
 await page.getByRole('button',{name:'Collapse all vendors',exact:true}).click();
 await page.getByRole('button',{name:'Save selections',exact:true}).click();await page.waitForURL(u=>u.pathname===base&&u.searchParams.get('scope')==='assigned');
 await expect(page.getByText('Campaign contact selections saved.',{exact:true})).toBeVisible();
 const saved=(await(await context.request.get('/api/v1'+path)).json()).data.vendors.find((v:any)=>v.id===company).contacts.find((c:any)=>c.id===contact);
 expect(saved.roles.production).toBe(!chosen.roles.production);expect(saved.roles.availability).toBe(chosen.roles.availability);
 await page.screenshot({path:'tmp/browser-tests/campaign-contacts-desktop.png',fullPage:false});
 const stale=await context.newPage();stale.on('dialog',d=>d.accept());await stale.goto(path);
 await row.locator('[data-campaign-role="contracts"]').setChecked(!saved.roles.contracts);
 await page.getByRole('button',{name:'Save selections',exact:true}).click();await page.waitForURL(u=>u.pathname===base&&u.searchParams.get('scope')==='assigned');
 const staleRow=stale.locator(`[data-campaign-contact="${contact}"]`);await staleRow.locator('[data-campaign-role="pop"]').setChecked(!saved.roles.pop);
 const response=stale.waitForResponse(r=>r.url().includes(`/campaigns/${campaign}/contacts?`)&&r.request().method()==='POST');await stale.getByRole('button',{name:'Save selections',exact:true}).click();expect((await response).status()).toBe(409);await expect(stale.getByRole('alert')).toContainText('Your choices are kept');expect(await staleRow.locator('[data-campaign-role="pop"]').isChecked()).toBe(!saved.roles.pop);await stale.close();
 expect((await context.request.patch(api,{data:{items:[{contact_id:contact,revision:saved.revision,roles:saved.roles}]}})).status()).toBe(403);
 await page.goto(base+`/new?company_id=${company}`);await page.getByLabel('First name',{exact:true}).fill('Browser');await page.getByLabel('Last name',{exact:true}).fill('Matrix contact');await page.getByLabel('Email',{exact:true}).fill('contact-browser@example.invalid');
 await page.getByRole('button',{name:'Add contact to campaign',exact:true}).click();await page.waitForURL('**/contacts?scope=assigned');await expect(page.getByText('Contact added to this campaign.',{exact:true})).toBeVisible();
 let data=(await(await context.request.get(api+'?scope=assigned&q='+encodeURIComponent(staff.company_name))).json()).data;
 const newPerson=data.vendors.find((v:any)=>v.id===company).contacts.find((c:any)=>c.name==='Browser Matrix contact');expect(newPerson.roles).toEqual({availability:true,production:true,contracts:true,pop:true});
 await page.goto(base+`/new?company_id=${company}`);await page.getByLabel('First name',{exact:true}).fill('Another');await page.getByLabel('Email',{exact:true}).fill('contact-browser@example.invalid');await page.getByRole('button',{name:'Add contact to campaign',exact:true}).click();await expect(page.getByRole('alert')).toBeVisible();await expect(page.getByText('This email already appears at this vendor.',{exact:false})).toBeVisible();await page.getByRole('checkbox',{name:'Allow another person with the same email at this vendor',exact:true}).check();await page.getByRole('button',{name:'Add contact to campaign',exact:true}).click();await page.waitForURL('**/contacts?scope=assigned');
 await page.goto(base+'/new');await page.getByLabel('New vendor name',{exact:true}).fill('Browser-only campaign vendor');await page.getByLabel('First name',{exact:true}).fill('Other company');await page.getByLabel('Email',{exact:true}).fill('contact-browser@example.invalid');await page.getByRole('button',{name:'Add contact to campaign',exact:true}).click();await page.waitForURL('**/contacts?scope=assigned');
 data=(await(await context.request.get(api+'?scope=assigned&q=Browser-only%20campaign%20vendor')).json()).data;expect(data.vendors).toHaveLength(1);expect(data.vendors[0].id).not.toBe(company);expect(data.vendors[0].contacts[0].id).not.toBe(newPerson.id);
 await page.goto(base+'/history');await expect(page.getByRole('heading',{name:'Contact selection history',exact:true})).toBeVisible();expect((await(await context.request.get(api+'/history')).json()).data.total).toBeGreaterThan(0);
 const after=(await(await context.request.get(`/api/v1/campaigns/${campaign}/rfp/vendors/${company}`)).json()).data;expect(after.request.revision).toBe(staff.request.revision);
 await page.setViewportSize({width:390,height:844});await page.goto(path);expect(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)).toBe(false);await page.screenshot({path:'tmp/browser-tests/campaign-contacts-mobile.png',fullPage:false});
 await page.goto(base+`/new?company_id=${company}`);expect(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)).toBe(false);await page.screenshot({path:'tmp/browser-tests/campaign-contact-create-mobile.png',fullPage:false});
});
