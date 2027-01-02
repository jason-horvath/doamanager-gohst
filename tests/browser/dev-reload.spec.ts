import {test,expect} from '@playwright/test';
import {readFile,writeFile,stat} from 'node:fs/promises';

test('source rebuild keeps the browser styled and connected',async({page})=>{
 test.skip(process.env.DOA_DEV_ASSETS_CHECK!=='1','Requires the running development service');
 const failures:string[]=[];page.on('requestfailed',r=>{if(r.failure()?.errorText.includes('CONNECTION_REFUSED'))failures.push(r.url());});
 await page.goto('/auth/login');await expect(page.getByRole('button',{name:'Show password',exact:true})).toBeVisible();
 const markerBefore=(await stat('.gohst-reload')).mtimeMs;
 const original=await readFile('views/layouts/auth.templ');await writeFile('views/layouts/auth.templ',original);
 await expect.poll(async()=>(await stat('.gohst-reload')).mtimeMs,{timeout:20000}).toBeGreaterThan(markerBefore);
 await expect(page.getByRole('heading',{name:'Sign in to your workspace',exact:true})).toBeVisible();
 await expect(page.getByRole('button',{name:'Show password',exact:true})).toBeVisible();
 expect(await page.evaluate(()=>getComputedStyle(document.body).fontFamily.toLowerCase())).not.toContain('times');
 expect(failures).toEqual([]);
});
