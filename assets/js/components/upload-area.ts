const prettySize=(bytes:number)=>bytes>=1048576?`${(bytes/1048576).toFixed(1)} MB`:bytes>=1024?`${(bytes/1024).toFixed(1)} KB`:`${bytes} bytes`;
export function initUploadAreas(root:ParentNode=document):void{
 for(const area of Array.from(root.querySelectorAll<HTMLElement>('[data-upload-area]'))){
  if(area.dataset.uploadReady)continue;area.dataset.uploadReady='true';
  const input=area.querySelector<HTMLInputElement>('input[type=file]');const container=area.parentElement;
  if(!input||!container)continue;
  const selection=container.querySelector<HTMLElement>('[data-upload-selection]'),list=container.querySelector<HTMLElement>('[data-upload-files]'),error=container.querySelector<HTMLElement>('[data-upload-error]');let depth=0;
  const report=(message:string)=>{if(error)error.textContent=message;input.setCustomValidity(message);input.setAttribute('aria-invalid',String(Boolean(message)));selection?.classList.toggle('hidden',!message&&!input.files?.length);};
  const validate=(files:File[])=>{
   const max=input.multiple?(Number(area.dataset.maxFiles)||0):1,bytes=Number(area.dataset.maxBytes)||0;
   if(max>0&&files.length>max)return `Choose at most ${max} ${max===1?'file':'files'}.`;
   if(files.some(file=>file.size===0))return 'Choose nonempty files.';
   if(bytes&&files.reduce((sum,file)=>sum+file.size,0)>bytes)return `Keep this selection within ${prettySize(bytes)}.`;
   const accepts=input.accept.split(',').map(value=>value.trim().toLowerCase()).filter(Boolean);
   if(accepts.length&&files.some(file=>!accepts.some(type=>type.startsWith('.')?file.name.toLowerCase().endsWith(type):!file.type?true:type.endsWith('/*')?file.type.toLowerCase().startsWith(type.slice(0,-1)):file.type.toLowerCase()===type)))return 'Choose a supported file format shown above.';
   return '';
  };
  const refresh=()=>{const files=Array.from(input.files||[]);report(validate(files));list?.replaceChildren();for(const file of files){const item=document.createElement('li');item.textContent=`${file.name} · ${prettySize(file.size)}`;list?.append(item);}selection?.classList.toggle('hidden',files.length===0);};
  input.addEventListener('change',refresh);
  container.querySelector<HTMLButtonElement>('[data-upload-clear]')?.addEventListener('click',()=>{input.value='';input.dispatchEvent(new Event('change',{bubbles:true}));input.focus();});
  area.addEventListener('dragenter',event=>{if(!event.dataTransfer?.types.includes('Files'))return;event.preventDefault();depth++;area.dataset.dragging='true';});
  area.addEventListener('dragover',event=>{if(!event.dataTransfer?.types.includes('Files'))return;event.preventDefault();event.dataTransfer.dropEffect='copy';});
  area.addEventListener('dragleave',event=>{event.preventDefault();depth=Math.max(0,depth-1);if(!depth)delete area.dataset.dragging;});
  area.addEventListener('drop',event=>{event.preventDefault();depth=0;delete area.dataset.dragging;if(!event.dataTransfer||input.disabled)return;const files=Array.from(event.dataTransfer.files);if(!files.length){report('Drop files rather than folders.');return;}const problem=validate(files);if(problem){report(problem);return;}const transfer=new DataTransfer();for(const file of files)transfer.items.add(file);input.files=transfer.files;input.dispatchEvent(new Event('change',{bubbles:true}));});
  input.form?.addEventListener('reset',()=>queueMicrotask(refresh));
 }
}
initUploadAreas();
// Prevent a file dropped outside an upload target from replacing a dirty form.
if(document.querySelector('[data-upload-area]'))for(const type of ['dragover','drop'])document.addEventListener(type,event=>{const drag=event as DragEvent;if(drag.dataTransfer?.types.includes('Files'))event.preventDefault();});
