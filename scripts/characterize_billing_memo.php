<?php
// Execute only the original pure memo method with in-memory code rows. No DB or provider.
if(PHP_SAPI!=='cli')exit(1);
$root=$argv[1]??'';
$source=file_get_contents($root.'/report_quickbooksInvoiceExport.php');
if(!preg_match('/function generateNoteToCustomer\(array \$row\): string\s*\{[\s\S]*?\n\}/',$source,$matches))throw new RuntimeException('Original memo helper not found');
class AgencyBillingCode {public static array $rows=[];public static function findByBillingEvent($id,$date,$kind){return self::$rows;}}
eval($matches[0]);
$cases=json_decode(stream_get_contents(STDIN),true,512,JSON_THROW_ON_ERROR);$out=[];
foreach($cases as$case){AgencyBillingCode::$rows=$case['codes'];$out[]=generateNoteToCustomer($case['row']);}
echo json_encode($out,JSON_THROW_ON_ERROR);
