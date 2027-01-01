// Private, offline PDF adapter. Business snapshots and authorization live in Go.
import { chromium } from '@playwright/test';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
let input='';for await(const chunk of process.stdin){input+=chunk;if(input.length>180*1024*1024)throw new Error('Document bundle exceeds limit');}
const data=JSON.parse(input);
const browser=await chromium.launch({channel:'chrome',headless:true});
let pdf;
try{
 const page=await browser.newPage({javaScriptEnabled:false});
 await page.route('**/*',route=>route.abort());
 await page.setContent(Buffer.from(data.html,'base64').toString('utf8'),{waitUntil:'domcontentloaded'});
 pdf=await page.pdf({format:'A4',landscape:true,printBackground:true,preferCSSPageSize:true,displayHeaderFooter:true,headerTemplate:'<span></span>',footerTemplate:'<div style="font-size:9px;width:100%;text-align:center;color:#657080">DOA Manager · <span class="pageNumber"></span> / <span class="totalPages"></span></div>',margin:{top:'16mm',bottom:'18mm',left:'16mm',right:'16mm'}});
}finally{await browser.close();}
if(!data.attachments?.length){await new Promise((resolve,reject)=>process.stdout.write(pdf,error=>error?reject(error):resolve()));process.exit(0);}
const root=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
const result=spawnSync(process.env.CONTRACT_PYTHON||path.join(root,'.local/contract-tools/bin/python'),[path.join(root,'scripts/contracts/merge.py')],{input:JSON.stringify({primary:pdf.toString('base64'),attachments:data.attachments}),maxBuffer:160*1024*1024});
if(result.status!==0)throw new Error('Supporting document merge failed: '+(result.stderr?.toString().slice(0,1000)||result.error?.message||'unknown error'));
process.stdout.write(result.stdout);
