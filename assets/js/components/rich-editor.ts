import {Editor} from '@tiptap/core';
import StarterKit from '@tiptap/starter-kit';
import TextAlign from '@tiptap/extension-text-align';
import {TextStyleKit} from '@tiptap/extension-text-style';
import {TableKit} from '@tiptap/extension-table';

// Editors are scoped to their own root; no document-wide events or shared state.
export function mountRichEditors(): void {
 document.querySelectorAll<HTMLElement>('[data-rich-editor]').forEach(root=>{
  const source=root.querySelector<HTMLTextAreaElement>('[data-rich-source]')!;
  const mount=root.querySelector<HTMLElement>('[data-editor-mount]')!;
  const toolbar=root.querySelector<HTMLElement>('[data-toolbar]')!;
  const status=root.querySelector<HTMLElement>('[data-editor-status]')!;
  const dialog=root.querySelector<HTMLElement>('[data-link-dialog]')!;
  const url=root.querySelector<HTMLInputElement>('[data-link-url]')!;
  const editor=new Editor({
   element:mount, extensions:[TextStyleKit,StarterKit.configure({link:{openOnClick:false,autolink:false}}),TextAlign.configure({types:['heading','paragraph']}),TableKit.configure({table:{resizable:false}})],
   content:source.dataset.html ?? source.value,
   injectCSS:false,
   editorProps:{attributes:{class:'min-h-48 max-h-[32rem] overflow-y-auto px-4 py-3 outline-none',role:'textbox','aria-multiline':'true','aria-labelledby':source.id+'-label','aria-describedby':source.id+'-error','aria-invalid':source.getAttribute('aria-invalid') || 'false'}},
   // Keep the original value untouched until an actual content edit. Tiptap's
   // initial schema normalization must not rewrite historical HTML on save.
   onUpdate:({editor})=>{source.disabled=false;source.value=editor.getHTML();status.textContent='Changes will be saved when you save this form.';},
   onTransaction:()=>queueMicrotask(updateToolbar),
  });
  function updateToolbar():void {
   root.querySelectorAll<HTMLButtonElement>('[data-command]').forEach(button=>{
    const action=button.dataset.command!;
    let active=false;
    if(action.startsWith('heading'))active=editor.isActive('heading',{level:Number(action.slice(-1))});
    else if(['left','center','right'].includes(action))active=editor.isActive({textAlign:action});
    else active=editor.isActive(action);
    button.setAttribute('aria-pressed',String(active));
    if(action==='undo')button.disabled=!editor.can().undo();
    if(action==='redo')button.disabled=!editor.can().redo();
    if(['addRow','addColumn','deleteRow','deleteColumn','deleteTable'].includes(action))button.disabled=!editor.isActive('table');
   });
  }
  const actions:Record<string,()=>unknown>={
   bold:()=>editor.chain().focus().toggleBold().run(),italic:()=>editor.chain().focus().toggleItalic().run(),underline:()=>editor.chain().focus().toggleUnderline().run(),strike:()=>editor.chain().focus().toggleStrike().run(),
   paragraph:()=>editor.chain().focus().setParagraph().run(),heading1:()=>editor.chain().focus().toggleHeading({level:1}).run(),heading2:()=>editor.chain().focus().toggleHeading({level:2}).run(),heading3:()=>editor.chain().focus().toggleHeading({level:3}).run(),
   bulletList:()=>editor.chain().focus().toggleBulletList().run(),orderedList:()=>editor.chain().focus().toggleOrderedList().run(),indent:()=>editor.chain().focus().sinkListItem('listItem').run(),outdent:()=>editor.chain().focus().liftListItem('listItem').run(),blockquote:()=>editor.chain().focus().toggleBlockquote().run(),
   left:()=>editor.chain().focus().setTextAlign('left').run(),center:()=>editor.chain().focus().setTextAlign('center').run(),right:()=>editor.chain().focus().setTextAlign('right').run(),
   link:()=>{dialog.hidden=false;url.value=String(editor.getAttributes('link').href||'');url.focus();},unlink:()=>editor.chain().focus().unsetLink().run(),
   table:()=>editor.chain().focus().insertTable({rows:3,cols:3,withHeaderRow:true}).run(),addRow:()=>editor.chain().focus().addRowAfter().run(),addColumn:()=>editor.chain().focus().addColumnAfter().run(),deleteRow:()=>editor.chain().focus().deleteRow().run(),deleteColumn:()=>editor.chain().focus().deleteColumn().run(),deleteTable:()=>editor.chain().focus().deleteTable().run(),
   horizontalRule:()=>editor.chain().focus().setHorizontalRule().run(),clear:()=>editor.chain().focus().unsetAllMarks().clearNodes().run(),undo:()=>editor.chain().focus().undo().run(),redo:()=>editor.chain().focus().redo().run(),
  };
  toolbar.addEventListener('mousedown',event=>{if((event.target as Element).closest('button'))event.preventDefault();});
  toolbar.addEventListener('click',event=>{
   const button=(event.target as Element).closest<HTMLButtonElement>('[data-command]');
   if(button)actions[button.dataset.command!]?.();
  });
  root.querySelector('[data-link-apply]')!.addEventListener('click',()=>{
   const href=url.value.trim();
   if(href&&!/^(https?:\/\/|mailto:|tel:)/i.test(href)){status.textContent='Use an http, https, mailto or tel link.';return;}
   if(href)editor.chain().focus().extendMarkRange('link').setLink({href}).run();
   else editor.chain().focus().unsetLink().run();
   dialog.hidden=true;
  });
  root.querySelector<HTMLInputElement>('[data-text-color]')?.addEventListener('input',event=>editor.chain().focus().setColor((event.target as HTMLInputElement).value).run());
  root.querySelector<HTMLSelectElement>('[data-font-size]')?.addEventListener('change',event=>{
   const size=(event.target as HTMLSelectElement).value;
   if(size)editor.chain().focus().setFontSize(size).run();else editor.chain().focus().unsetFontSize().run();
  });
  root.querySelector('[data-link-cancel]')!.addEventListener('click',()=>{dialog.hidden=true;editor.commands.focus();});
  source.hidden=true;source.disabled=true;root.querySelector<HTMLElement>('[data-editor-shell]')!.hidden=false;toolbar.hidden=false;mount.hidden=false;updateToolbar();
 });
}
