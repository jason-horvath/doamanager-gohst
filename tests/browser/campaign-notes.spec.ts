import {test,expect,Page} from '@playwright/test';

async function signIn(page:Page){
 await page.goto('/auth/login');
 await page.getByLabel('Email address',{exact:true}).fill(process.env.DOA_BROWSER_STAFF_EMAIL!);
 await page.getByLabel('Password',{exact:true}).fill(process.env.DOA_BROWSER_STAFF_PASSWORD!);
 await page.getByRole('button',{name:'Sign in',exact:true}).click();await page.waitForURL('**/dashboard');
}

test('actual notes, filters, formatted create/edit, conflicts, delete/restore and history',async({page,context})=>{
 test.skip(process.env.DOA_ALLOW_NOTE_MUTATIONS!=='1','Run the isolated campaign Notes harness');test.setTimeout(90000);
 const id=process.env.DOA_NOTES_CAMPAIGN!,base=`/campaigns/${id}/notes`;
 const unauth=await context.request.get(`/api/v1${base}`);expect(unauth.status()).toBe(401);
 await signIn(page);await page.goto(base);
 await expect(page.getByRole('heading',{name:'Notes',exact:true})).toBeVisible();await expect(page.locator('article').first()).toBeVisible();
 expect(await page.locator('script[src*="rich-edit"],script[src*="richEdit"]').count()).toBe(0);
 await page.screenshot({path:'tmp/browser-tests/campaign-notes-desktop.png',fullPage:false});
 await page.getByRole('link',{name:'Add note',exact:true}).click();
 const editor=page.getByRole('textbox',{name:'Note',exact:true});await expect(editor).toBeVisible();
 await page.getByRole('button',{name:'Save note',exact:true}).click();await expect(page.getByRole('alert')).toContainText('not been saved');await expect(page.getByText('Enter a note before saving.',{exact:true})).toBeVisible();
 await editor.fill('Browser decision');await editor.press('ControlOrMeta+A');await page.getByRole('button',{name:'Bold',exact:true}).click();
 await page.getByRole('button',{name:'Save note',exact:true}).click();await page.waitForURL('**'+base);
 await expect(page.getByRole('status')).toHaveText('Note added.');
 await page.getByRole('searchbox',{name:'Search',exact:true}).fill('Browser decision');await page.getByRole('button',{name:'Search',exact:true}).click();
 let card=page.locator('article').filter({hasText:'Browser decision'});await expect(card).toHaveCount(1);
 const recordID=(await card.getAttribute('id'))!.replace('note-','');expect((await(await context.request.get(`/api/v1${base}/${recordID}`)).json()).data.body).toContain('<strong>Browser decision</strong>');
 await card.getByRole('link',{name:'Edit note',exact:true}).click();
 const stale=await context.newPage();await stale.goto(`${base}/${recordID}/edit`);
 await page.getByRole('textbox',{name:'Note',exact:true}).fill('Current campaign decision');
 await page.getByRole('button',{name:'Save note',exact:true}).click();await page.waitForURL('**'+base);
 await stale.getByRole('textbox',{name:'Note',exact:true}).fill('Unsaved concurrent decision');
 const conflict=stale.waitForResponse(r=>r.url().endsWith(`/${recordID}/edit`)&&r.request().method()==='POST');await stale.getByRole('button',{name:'Save note',exact:true}).click();expect((await conflict).status()).toBe(409);await expect(stale.getByRole('alert')).toContainText('This note changed');await expect(stale.getByRole('textbox',{name:'Note',exact:true})).toContainText('Unsaved concurrent decision');await stale.close();
 await page.getByRole('searchbox',{name:'Search',exact:true}).fill('Current campaign decision');await page.getByRole('button',{name:'Search',exact:true}).click();
 card=page.locator('article').filter({hasText:'Current campaign decision'});
 await card.getByRole('link',{name:'Delete note',exact:true}).click();
 await expect(page.getByRole('heading',{name:'Delete this note?',exact:true})).toBeVisible();
 const current=(await (await context.request.get(`/api/v1${base}/${recordID}`)).json()).data;expect(current.is_deleted).toBe(false);
 const noCSRF=await context.request.post(`/api/v1${base}/${recordID}/delete`,{data:{revision:current.revision}});expect(noCSRF.status()).toBe(403);
 await page.getByRole('button',{name:'Delete note',exact:true}).click();await page.waitForURL('**'+base);
 await page.getByLabel('Records',{exact:true}).selectOption('deleted');await page.getByRole('button',{name:'Search',exact:true}).click();
 card=page.locator('article').filter({hasText:'Current campaign decision'});await expect(card).toHaveCount(1);
 await card.getByRole('button',{name:'Restore note',exact:true}).click();await page.waitForURL('**'+base);
 card=page.locator('article').filter({hasText:'Current campaign decision'});await expect(card).toHaveCount(1);
 await card.getByRole('link',{name:'History',exact:true}).click();await expect(page.getByRole('heading',{name:'Note history',exact:true})).toBeVisible();
 const history=(await(await context.request.get(`/api/v1${base}/${recordID}/history`)).json()).data;expect(history.total).toBe(4);expect(history.items.map((e:any)=>e.action)).toEqual(['restored','deleted','updated','created']);
 await page.setViewportSize({width:390,height:844});await page.goto(base);expect(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)).toBe(false);await page.screenshot({path:'tmp/browser-tests/campaign-notes-mobile.png',fullPage:false});
 await page.getByRole('link',{name:'Add note',exact:true}).click();await expect(page.getByRole('textbox',{name:'Note',exact:true})).toBeVisible();expect(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)).toBe(false);await page.screenshot({path:'tmp/browser-tests/campaign-note-editor-mobile.png',fullPage:false});
});
