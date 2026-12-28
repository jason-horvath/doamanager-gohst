import "../components/upload-area";
const files = document.querySelector<HTMLInputElement>('input[type=file][name=document][multiple]');
const titles = document.querySelector<HTMLElement>('[data-document-titles]');
if(files&&titles){
 files.addEventListener('change',()=>{
  titles.replaceChildren();const list=Array.from(files.files||[]);
  files.setCustomValidity(list.length>20?'Choose at most 20 files.':list.reduce((sum,f)=>sum+f.size,0)>32*1024*1024?'Keep one upload within 32 MB.':'');
  if(list.length<2)return;
  const intro=document.createElement('p');intro.className='text-sm text-slate-600';intro.textContent='Set a title for each selected file. Shared document settings apply to every file in this upload.';titles.append(intro);
  for(const [i,file]of list.entries()){
   const label=document.createElement('label');label.className='block space-y-2 text-sm font-medium text-slate-700';label.textContent=file.name;
   const input=document.createElement('input');input.type='text';input.name=`document_title_${i}`;input.maxLength=128;input.value=file.name.slice(0,128);input.className='block w-full rounded-lg border border-slate-300 bg-white px-3 py-3 text-sm';label.append(input);titles.append(label);
  }
 });
}
