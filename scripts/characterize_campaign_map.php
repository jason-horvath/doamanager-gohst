<?php
// Evaluate only the original map SELECT construction, stopping before rendering/provider/file operations.
if(PHP_SAPI!=='cli')exit(1);
$root=$argv[1]??'';$campaign=(int)($argv[2]??0);$marketId=(int)($argv[3]??0);if(!$root||$campaign<=0)exit(2);
define('IS_AGENCY',false);
function sourceRows($sql){
 if(!preg_match('/^\s*SELECT\b/i',$sql)||str_contains($sql,';'))throw new RuntimeException('Read SELECT required');
 $cmd=['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --xml --quick --default-character-set=utf8mb4 doa_manager'];
 $process=proc_open($cmd,[0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']],$pipes);fwrite($pipes[0],'SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;'.$sql.';ROLLBACK;');fclose($pipes[0]);$xml=stream_get_contents($pipes[1]);fclose($pipes[1]);$err=stream_get_contents($pipes[2]);fclose($pipes[2]);if(proc_close($process)!==0)throw new RuntimeException('Source query failed: '.$err);$out=[];foreach(simplexml_load_string($xml)->row as$row){$r=[];foreach($row->field as$f)$r[(string)$f['name']]=(string)$f;$out[]=$r;}return $out;
}
$p=(object)sourceRows('SELECT * FROM proposal WHERE id='.$campaign)[0];$proposalId=$campaign;
$text=file_get_contents($root.'/mapTemplate.php');$begin=strpos($text,'$sql = "');$end=strpos($text,'$mapBillboardArr = $db->getRows($sql);',$begin);if($begin===false||$end===false)throw new RuntimeException('Source boundary changed');$construction=substr($text,$begin,$end-$begin);$result=[];
foreach([true,false]as$removeLeaveOnMap){eval($construction);$rows=sourceRows($sql);$result[$removeLeaveOnMap?'selected':'with_map_only']=array_map(fn($b)=>['id'=>(int)$b['id'],'market_id'=>(int)$b['marketId'],'number'=>$b['unitNumber'],'latitude'=>$b['latitude'],'longitude'=>$b['longitude']],$rows);}
$ids=array_values(array_unique(array_column($result['with_map_only'],'id')));
$result['completed_history_corrected']=[];
if($ids){
 $agency=(int)$p->agencyId;$client=(int)$p->clientId;
 $history=sourceRows("SELECT bp.billboardId AS id,COUNT(DISTINCT CASE WHEN p.agencyId=$agency AND $agency>0 THEN p.id END) AS agency,COUNT(DISTINCT CASE WHEN p.clientId=$client AND $client>0 THEN p.id END) AS client FROM billboard_pop bp JOIN proposal p ON p.id=bp.proposalId WHERE bp.rowStatus=1 AND p.rowStatus=1 AND p.jobStatus=2 AND p.id<>$campaign AND(p.agencyId=$agency AND $agency>0 OR p.clientId=$client AND $client>0) AND bp.billboardId IN(".implode(',',$ids).") AND EXISTS(SELECT 1 FROM proposal_billboard pb WHERE pb.proposalId=p.id AND pb.billboardId=bp.billboardId AND pb.status=1 AND pb.rowStatus=1) GROUP BY bp.billboardId");
 foreach($history as$row)$result['completed_history_corrected'][]=['id'=>(int)$row['id'],'agency'=>(int)$row['agency'],'client'=>(int)$row['client']];
}
echo json_encode($result,JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR)."\n";
