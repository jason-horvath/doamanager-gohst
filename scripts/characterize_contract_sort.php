<?php
namespace PhpOffice\PhpSpreadsheet\Reader { interface IReadFilter{} }
namespace {
require $argv[1].'/core/Contracts/SpreadsheetContractSorter.php';
$cases=json_decode(stream_get_contents(STDIN),true,512,JSON_THROW_ON_ERROR);$out=[];
$tokenMethod=new \ReflectionMethod(\DOA\Contracts\SpreadsheetContractSorter::class,'tokensFromValue');
foreach($cases as $c){$header=$c['header'];$rows=[];foreach($c['rows'] as $i=>$values){$tokens=[];foreach($values as $v)foreach($tokenMethod->invoke(null,$v) as $token)$tokens[$token]=true;$rows[]=['rowNumber'=>$i+2,'values'=>$values,'tokens'=>array_keys($tokens)];}
$_SESSION['contract_spreadsheet_sorts']['fixture']=['proposalId'=>1,'columns'=>array_map(fn($i)=>['index'=>$i,'label'=>$header[$i]],array_keys($header)),'rows'=>$rows];
$out[]=\DOA\Contracts\SpreadsheetContractSorter::sortItems($c['lines'],'fixture',$c['column'],1,$c['mode']);}
echo json_encode($out,JSON_THROW_ON_ERROR);
}
