<?php
// Execute the original read helpers without booting PHP mutation handlers.
if(PHP_SAPI!=='cli')exit(1);
$root=$argv[1]??'';$campaign=(int)($argv[2]??0);if(!$root||$campaign<=0)exit(2);
class SourceCoverageDB{
 public function getRows($sql){
  if(!preg_match('/^\s*SELECT\b/i',$sql)||str_contains($sql,';'))throw new RuntimeException('SELECT only');
  $cmd=['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --xml --quick --default-character-set=utf8mb4 doa_manager'];
  $p=proc_open($cmd,[0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']],$pipes);fwrite($pipes[0],"SET SESSION TRANSACTION READ ONLY;START TRANSACTION READ ONLY;".$sql.";ROLLBACK;");fclose($pipes[0]);$xml=stream_get_contents($pipes[1]);fclose($pipes[1]);$err=stream_get_contents($pipes[2]);fclose($pipes[2]);if(proc_close($p)!==0)throw new RuntimeException('Source read helper failed');$res=simplexml_load_string($xml);$out=[];foreach($res->row as $row){$v=[];foreach($row->field as $f)$v[(string)$f['name']]=(string)$f;$out[]=$v;}
  if(preg_match('/SELECT\s+DISTINCT\s+b.id AS billboardId/i',$sql))$GLOBALS['source_awaiting_ids']=array_map(fn($r)=>(int)$r['billboardId'],$out);
  return $out;
 }
}
$db=new SourceCoverageDB();define('IS_AGENCY',false);class EmailQueue{const EMAIL_TYPE_RFP_REQUEST=1;}function formatDate($v,$x=false){return $v;}
$names=['getRfpResponseCoverageDetails','emptyRfpResponseCoverageTotals','getRfpResponseTargetPoints','getRfpResponseNoResponseMapPayload','getDMA','getAdvertisingTypes'];
$tokens=token_get_all(file_get_contents($root.'/includes/class/class.proposal.php'));$methods='';
for($i=0;$i<count($tokens);$i++){
 if(!is_array($tokens[$i])||$tokens[$i][0]!==T_FUNCTION)continue;$name='';for($j=$i+1;$j<count($tokens);$j++){if(is_array($tokens[$j])&&$tokens[$j][0]===T_STRING){$name=$tokens[$j][1];break;}}if(!in_array($name,$names,true))continue;
 $code='';$depth=0;$opened=false;for($j=$i;$j<count($tokens);$j++){$t=$tokens[$j];$code.=is_array($t)?$t[1]:$t;if(is_array($t)&&in_array($t[0],[T_CURLY_OPEN,T_DOLLAR_OPEN_CURLY_BRACES],true))$depth++;if(!is_array($t)){if($t==='{'){$depth++;$opened=true;}elseif($t==='}'){$depth--;if($opened&&$depth===0)break;}}}
 $methods.='public '.(str_starts_with($name,'getRfp')||$name==='emptyRfpResponseCoverageTotals'?'static ':'').$code."\n";$i=$j;
}
eval('class Proposal {public $id;private $values;public function __construct($id){global $db;$this->id=(int)$id;$this->values=$db->getRows("SELECT campaignName,strength,startDate,endDate FROM proposal WHERE id=".$this->id)[0]??[];}public function __get($k){return $this->values[$k]??null;}'.$methods.'}');
$coverage=Proposal::getRfpResponseCoverageDetails($campaign);$maps=[];
foreach(array_slice($coverage['rows'],0,3)as$v){$payload=Proposal::getRfpResponseNoResponseMapPayload($campaign,$v['companyId']);$maps[(string)$v['companyId']]=['payload'=>$payload,'awaiting_ids'=>$GLOBALS['source_awaiting_ids']??[]];}
echo json_encode(['coverage'=>$coverage,'maps'=>$maps],JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR),"\n";
