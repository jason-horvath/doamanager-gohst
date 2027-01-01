<?php
// Execute only unchanged pure grouping helpers. Never load the PHP application.
if(PHP_SAPI!=='cli')exit(1);
$source=file_get_contents(($argv[1]??'').'/report_quickbooksInvoiceExport.php');
class Company {const BILLING_PREFERENCE_ONE_INVOICE_PER_UNIT='ONE_INVOICE_PER_UNIT';const BILLING_PREFERENCE_STANDARD='STANDARD';}
foreach(['assignInvoiceIdsToLineItems','getCodeKey']as$name){
 if(!preg_match('/function '.$name.'\([^\n]*\)[^\n]*\n\{[\s\S]*?\n\}/',$source,$match))throw new RuntimeException('Original grouping helper missing');
 eval($match[0]);
}
$cases=json_decode(stream_get_contents(STDIN),true,512,JSON_THROW_ON_ERROR);$out=[];
foreach($cases as$case){foreach($case as&$row){foreach($row['invoiceLineItems']as&$line){$line['billingCodeKey']=getCodeKey($row,$line['codes']);}unset($line);}unset($row);$out[]=assignInvoiceIdsToLineItems($case,100);}
echo json_encode($out,JSON_THROW_ON_ERROR);
