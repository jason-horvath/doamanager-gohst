import {test,expect} from '@playwright/test';

test('development login loads real CSS and its page script',async({page})=>{
 test.skip(process.env.DOA_DEV_ASSETS_CHECK!=='1','Requires the running development service');
 const failures:string[]=[];page.on('requestfailed',request=>failures.push(request.url()));
 await page.goto('/auth/login');
 await expect(page.getByRole('heading',{name:'Sign in to your workspace',exact:true})).toBeVisible();
 const toggle=page.getByRole('button',{name:'Show password',exact:true});await expect(toggle).toBeVisible();
 await toggle.click();await expect(page.getByLabel('Password',{exact:true})).toHaveAttribute('type','text');
 const presentation=await page.evaluate(()=>({font:getComputedStyle(document.body).fontFamily,background:getComputedStyle(document.body).backgroundColor,styles:Array.from(document.styleSheets).some(s=>s.href?.includes('/assets/css/entry.css'))}));
 expect(presentation.font.toLowerCase()).not.toContain('times');expect(presentation.styles).toBe(true);
 expect(failures.filter(url=>url.includes(':62401/'))).toEqual([]);
 await page.screenshot({path:'tmp/dev-login-restored.png',fullPage:false});
 await page.setViewportSize({width:390,height:844});
 expect(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth)).toBe(false);
 await page.screenshot({path:'tmp/dev-login-restored-mobile.png',fullPage:false});
});
