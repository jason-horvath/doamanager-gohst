import {installPurchaseHistory} from '../components/purchase-history-launcher';
const root=document.querySelector<HTMLElement>('[data-purchase-page]'),dialog=document.querySelector<HTMLElement>('[data-purchase-dialog]');
if(root&&dialog){const history=installPurchaseHistory(document,Number(dialog.dataset.campaign)),board=Number(root.dataset.board);if(board>0)void history.open(board)}
