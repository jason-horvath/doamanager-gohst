// Trusted, self-contained documents only. No URL, cookie, script or file loads.
import {chromium} from '@playwright/test';
import {spawnSync} from 'node:child_process';
import path from 'node:path';
import {fileURLToPath} from 'node:url';
let input='';
for await(const chunk of process.stdin){
 input+=chunk;
 if(input.length>512*1024*1024)throw Error('Campaign bundle exceeds limit');
}
const data=JSON.parse(input);
const browser=await chromium.launch({channel:'chrome',headless:true});
process.once('SIGTERM',async()=>{try{await browser.close();}finally{process.exit(143);}});
const parts=[];
try{
 const page=await browser.newPage({javaScriptEnabled:false});
 await page.route('**/*',route=>route.abort());
 for(const html of data.chunks){
  await page.setContent(html,{waitUntil:'load',timeout:60000});
  await page.evaluate(()=>document.fonts.ready);
  const bad=await page.evaluate(()=>Array.from(document.images).some(i=>!i.complete||i.naturalWidth===0));
  if(bad)throw Error('Required document image did not decode');
  const overflow=await page.locator('[data-pdf-page]').evaluateAll(nodes=>{
   const problems=[];
   for(const [i,node]of nodes.entries()){
    const footer=node.querySelector('footer');
    const flow=Array.from(node.children).filter(n=>n!==footer&&!n.classList.contains('absolute'));
    const bottom=()=>Math.max(0,...flow.map(n=>n.getBoundingClientRect().bottom));
    const limit=footer.getBoundingClientRect().top-16;
    const photo=node.querySelector('[data-pdf-photo]');
    // Keep whole photographs visible while allowing longer location/detail copy.
    if(photo&&bottom()>limit){
     photo.setAttribute('data-compact','');
    }
    if(node.scrollHeight>node.clientHeight+2||node.scrollWidth>node.clientWidth+2||bottom()>limit){
     problems.push({page:i+1,height:node.scrollHeight,width:node.scrollWidth,contentBottom:bottom(),limit});
    }
   }
   return problems;
  });
  if(overflow.length)throw Error('Document content exceeds a page: '+JSON.stringify(overflow));
  parts.push(Buffer.from(await page.pdf({format:'Letter',printBackground:true,preferCSSPageSize:true,margin:{top:0,bottom:0,left:0,right:0}})).toString('base64'));
 }
}finally{await browser.close();}
let pdf;
if(parts.length===1){pdf=Buffer.from(parts[0],'base64');}
else{
 const root=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
 const r=spawnSync(process.env.CONTRACT_PYTHON||path.join(root,'.local/contract-tools/bin/python'),[path.join(root,'scripts/contracts/merge.py')],{input:JSON.stringify({primary:parts[0],attachments:parts.slice(1)}),maxBuffer:160*1024*1024});
 if(r.status!==0)throw Error('Campaign PDF merge failed');
 pdf=r.stdout;
}
await new Promise((resolve,reject)=>process.stdout.write(pdf,e=>e?reject(e):resolve()));
