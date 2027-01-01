<?php
// Execute the actual legacy billing method, allowing SELECT only in a read-only source transaction.
if (PHP_SAPI !== 'cli') exit(1);
class DBObject {}
define('IS_AGENCY',false);
$root=$argv[1]??'';
if(!is_file($root.'/includes/class/class.proposal.php'))throw new RuntimeException('Source required');
class BillingReadProxy {
 public function getRows($sql) {
  if(!preg_match('/^\s*SELECT\b/i',$sql)||str_contains($sql,';'))throw new RuntimeException('Read query only');
  $sql=preg_replace('/^SELECT b\.unitNumber,/','SELECT b.unitNumber AS currentUnitNumber,',$sql,1);
  $query="SET SESSION TRANSACTION READ ONLY; START TRANSACTION WITH CONSISTENT SNAPSHOT; SELECT JSON_OBJECT('date',q.billingDate,'board_id',q.billboardId,'assignment_id',q.bpId,'flight_id',q.flightDateId,'line_id',q.listItemId,'amount',CAST(q.clientCurrentlyDue AS CHAR),'install',CAST(q.clientInstallCost AS CHAR),'production',CAST(q.clientProductionCost AS CHAR),'unit',q.currentUnitNumber,'market',q.marketName) FROM ($sql) q; ROLLBACK;";
  $command=['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager'];
  $pipes=[];$process=proc_open($command,[0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']],$pipes);fwrite($pipes[0],$query);fclose($pipes[0]);$out=stream_get_contents($pipes[1]);fclose($pipes[1]);$err=stream_get_contents($pipes[2]);fclose($pipes[2]);if(proc_close($process)!==0)throw new RuntimeException('Source read failed: '.$err);
  return array_map(fn($line)=>json_decode($line,true,512,JSON_THROW_ON_ERROR),array_filter(explode("\n",trim($out))));
 }
}
require $root.'/includes/class/class.sql.php';require $root.'/includes/class/class.proposal.php';
$db=new BillingReadProxy();$result=[];
foreach(array_slice($argv,2) as$id){if(!ctype_digit($id))throw new RuntimeException('Campaign ID required');$result[$id]=Proposal::getBillingDates((int)$id);}
echo json_encode($result,JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR)."\n";
