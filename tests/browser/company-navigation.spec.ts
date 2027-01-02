import {test,expect,Page} from '@playwright/test';

async function signIn(page: Page) {
 const email=process.env.DOA_BROWSER_STAFF_EMAIL,password=process.env.DOA_BROWSER_STAFF_PASSWORD;
 test.skip(!email||!password,'Set staff credentials for relationship verification');
 await page.goto('/auth/login');
 await page.getByLabel('Email address',{exact:true}).fill(email!);
 await page.getByLabel('Password',{exact:true}).fill(password!);
 await page.getByRole('button',{name:'Sign in',exact:true}).click();
 await page.waitForURL('**/dashboard');
}

test('company-type navigation stays scoped and contact drawers preserve page context',async({page,context})=>{
 await page.setViewportSize({width:1440,height:1050});await signIn(page);
 for (const [slug,label,type] of [['vendors','Vendors',3],['agencies','Agencies',2],['clients','Clients',1]] as const) {
  const path=`/companies/${slug}`;
  await page.goto(path);
  await expect(page.getByRole('heading',{name:label,exact:true})).toBeVisible();
  const sidebar=page.locator('aside');
  await expect(sidebar.getByRole('link',{name:label,exact:true})).toHaveAttribute('aria-current','page');
  await expect(sidebar.locator('a[aria-current="page"]')).toHaveCount(1);
  const data=(await (await context.request.get(`/api/v1${path}?type_id=999`)).json()).data;
  expect(data.filter.type_id).toBe(type);
  expect(data.items.every((c:any)=>c.type_id===type)).toBe(true);
  const general=(await (await context.request.get(`/api/v1/companies?type_id=${type}`)).json()).data;
  expect(data.total).toBe(general.total);
  expect(data.items.map((c:any)=>c.id)).toEqual(general.items.map((c:any)=>c.id));
  if(data.items.length) {
   await page.getByLabel('Search',{exact:true}).fill(String(data.items[0].id));
   await page.getByRole('button',{name:'Search',exact:true}).click();
   await expect(page).toHaveURL(new RegExp(`${path}\\?`));
   await expect(page.locator('tbody tr').first()).toContainText(data.items[0].name);
  }
  await page.getByRole('link',{name:'Clear filters',exact:true}).click();await expect(page).toHaveURL(new RegExp(`${path}$`));
  if(data.total>25) {
   await page.getByRole('link',{name:'Next',exact:true}).click();await expect(page).toHaveURL(new RegExp(`${path}\\?.*page=2`));
  }
 }
 await page.goto('/companies');await expect(page.getByLabel('Company type',{exact:true})).toBeVisible();
 const candidates=(await (await context.request.get('/api/v1/contacts')).json()).data.items;
 let contact:any;
 for(const candidate of candidates) {
  if(candidate.company_id>0 && (await context.request.get(`/api/v1/companies/${candidate.company_id}`)).status()===200) {contact=candidate;break;}
 }
 expect(contact,'A real linked contact is needed to exercise a company profile').toBeTruthy();
 await page.goto(`/companies/${contact.company_id}`);
 const all=page.getByRole('link',{name:'View all contacts',exact:false});await all.click();
 const row=page.locator(`[data-contact-row="${contact.id}"]`);
 const link=row.getByRole('link',{name:`Quick edit ${[contact.first_name,contact.last_name].filter(Boolean).join(' ')}`,exact:true});
 await link.click();const drawer=page.getByRole('dialog',{name:'Edit contact',exact:true});await expect(drawer).toBeVisible();
 await expect(drawer.getByLabel('First name',{exact:true})).toHaveValue(contact.first_name);
 await expect(drawer.getByLabel('Delivery email',{exact:true})).toHaveValue(contact.email);
 await expect(drawer.locator('input[name="revision"]')).toHaveValue(String(contact.revision));
 await expect(drawer.getByRole('checkbox',{name:'Billing',exact:true})).toBeChecked({checked:contact.responsibilities.billing});
 await expect(page.locator('script[src*="richEdit"],script[src*="rich-edit"]')).toHaveCount(0);
 const originalURL=page.url();await page.keyboard.press('Escape');await expect(drawer).not.toBeVisible();await expect(link).toBeFocused();
 await link.click();await expect(drawer.getByLabel('Title',{exact:true})).toBeVisible();
 await drawer.getByLabel('Title',{exact:true}).fill('Unsaved drawer check');
 page.once('dialog',dialog=>dialog.dismiss());await page.keyboard.press('Escape');await expect(drawer).toBeVisible();
 await expect(drawer.getByLabel('Title',{exact:true})).toHaveValue('Unsaved drawer check');
 page.once('dialog',dialog=>dialog.accept());await page.keyboard.press('Escape');await expect(drawer).not.toBeVisible();expect(page.url()).toBe(originalURL);
 await page.goto(`/companies/${contact.company_id}`);
 const companyLink=page.locator('[data-contact-edit]').first();
 if(await companyLink.count()) {
  await companyLink.click();await expect(drawer).toBeVisible();
  await expect(drawer.getByLabel('First name',{exact:true})).toBeVisible();
  await page.screenshot({path:'tmp/browser-tests/contact-drawer-desktop.png'});
  await page.setViewportSize({width:390,height:844});
  expect(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)).toBe(false);
  await expect(drawer.getByRole('button',{name:'Close contact editor',exact:true})).toBeVisible();
  await page.screenshot({path:'tmp/browser-tests/contact-drawer-mobile.png'});
  await page.keyboard.press('Escape');
 }
 const after=(await (await context.request.get(`/api/v1/contacts/${contact.id}`)).json()).data;expect(after.revision).toBe(contact.revision);
 await page.getByRole('button',{name:'Sign out',exact:true}).click();await page.waitForURL('**/auth/login');
 expect((await context.request.get(`/contacts/${contact.id}/quick-edit`)).status()).toBe(401);
 expect((await context.request.get('/api/v1/companies/vendors')).status()).toBe(401);
});

test('contact drawer saves through CRM with validation, audit, conflicts and preserved unedited fields',async({page,context})=>{
 test.skip(process.env.DOA_ALLOW_CRM_MUTATIONS!=='1','Mutations run in the disposable actual-source database only');
 await signIn(page);
 const id=Number(process.env.DOA_REAL_CONTACT_ID);expect(id).toBeGreaterThan(0);
 const original=(await (await context.request.get(`/api/v1/contacts/${id}`)).json()).data;
 await page.goto(`/companies/${original.company_id}`);
 let opener=page.locator(`[data-contact-row="${id}"] [data-contact-edit]`);
 await opener.click();const drawer=page.getByRole('dialog',{name:'Edit contact',exact:true});
 await expect(drawer.getByLabel('Delivery email',{exact:true})).toBeVisible();
 const csrf=await drawer.locator('input[name="csrf_token"]').inputValue();
 await drawer.getByLabel('Delivery email',{exact:true}).fill('invalid changed email');
 const invalid=page.waitForResponse(r=>r.url().endsWith(`/api/v1/contacts/${id}`)&&r.request().method()==='PATCH');
 await drawer.getByRole('button',{name:'Save changes',exact:true}).click();expect((await invalid).status()).toBe(422);
 await expect(drawer.getByLabel('Delivery email',{exact:true})).toHaveValue('invalid changed email');
 await expect(drawer.getByLabel('Delivery email',{exact:true})).toHaveAttribute('aria-invalid','true');
 await drawer.getByLabel('Delivery email',{exact:true}).fill(original.email);
 const title=original.title+' [drawer verification]';await drawer.getByLabel('Title',{exact:true}).fill(title);
 await drawer.getByRole('checkbox',{name:'Billing',exact:true}).setChecked(!original.responsibilities.billing);
 await drawer.getByRole('button',{name:'Save changes',exact:true}).click();await expect(drawer).not.toBeVisible();
 const saved=(await (await context.request.get(`/api/v1/contacts/${id}`)).json()).data;
 expect(saved.title).toBe(title.trim());expect(saved.revision).toBe(original.revision+1);expect(saved.responsibilities.billing).toBe(!original.responsibilities.billing);
 for(const key of ['address','address2','city','state_id','postal_code','internal_note','responsibility_text','company_id','status','row_status'])expect(saved[key]).toEqual(original[key]);
 const row=page.locator(`[data-contact-row="${id}"]`);await expect(row.locator('[data-contact-field="title"]')).toHaveText(title.trim());
 const history=(await (await context.request.get(`/api/v1/contacts/${id}/history`)).json()).data;expect(history.items[0].after.title).toBe(title.trim());
 // A no-op remains a no-op through the drawer transport.
 await opener.click();await expect(drawer.getByLabel('Title',{exact:true})).toHaveValue(saved.title);
 await drawer.getByRole('button',{name:'Save changes',exact:true}).click();await expect(drawer).not.toBeVisible();
 expect((await (await context.request.get(`/api/v1/contacts/${id}`)).json()).data.revision).toBe(saved.revision);
 // Another editor wins first; the drawer keeps unsaved input and requires an explicit refresh.
 await opener.click();await expect(drawer.getByLabel('Title',{exact:true})).toHaveValue(saved.title);
 await drawer.getByLabel('Title',{exact:true}).fill('Stale drawer overwrite');
 expect((await context.request.patch(`/api/v1/contacts/${id}`,{headers:{'X-CSRF-Token':csrf},data:{revision:saved.revision,title:'Concurrent contact edit'}})).status()).toBe(200);
 const conflict=page.waitForResponse(r=>r.url().endsWith(`/api/v1/contacts/${id}`)&&r.request().method()==='PATCH');
 await drawer.getByRole('button',{name:'Save changes',exact:true}).click();expect((await conflict).status()).toBe(409);
 await expect(drawer.getByLabel('Title',{exact:true})).toHaveValue('Stale drawer overwrite');await expect(drawer.getByRole('button',{name:'Save changes',exact:true})).toBeDisabled();
 page.once('dialog',dialog=>dialog.accept());await drawer.getByRole('button',{name:'Reload current contact',exact:true}).click();
 await expect(drawer.getByLabel('Title',{exact:true})).toHaveValue('Concurrent contact edit');await expect(drawer.getByRole('button',{name:'Save changes',exact:true})).toBeEnabled();
 await page.keyboard.press('Escape');
 // Restore the disposable record while keeping evidence in its audit history.
 const current=(await (await context.request.get(`/api/v1/contacts/${id}`)).json()).data;
 expect((await context.request.patch(`/api/v1/contacts/${id}`,{headers:{'X-CSRF-Token':csrf},data:{revision:current.revision,title:original.title,billing:original.responsibilities.billing}})).status()).toBe(200);
});
