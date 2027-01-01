<?php
// Pure SQL builder plus a forced read-only source query. No legacy app boot.
$root=$argv[1]??'';$campaign=(int)($argv[2]??0);if(!$root||$campaign<=0)exit(2);
class DBObject{}
define('IS_AGENCY',false);
require $root.'/includes/class/class.sql.php';
$statement=new SQL('proposal_billing',[
 'v_billingPerDiem'=>'v_billingPerDiem_hold_and_job',
 'p.status = 2 and p.jobStatus <> 3'=>'(`p`.`status` = 5 OR (`p`.`status` = 2 and `p`.`jobStatus`))',
 "AND 'p' = 'p'"=>' AND p.id='.$campaign,
]);
$query="SELECT JSON_OBJECT('assignment_id',bpId,'vendor_id',vendorId,'amount',CAST(SUM(vendorCurrentlyDue) AS CHAR),'client_amount',CAST(SUM(clientCurrentlyDue) AS CHAR)) FROM (".$statement->sql.") billing WHERE proposalId=".$campaign." AND bpId IS NOT NULL GROUP BY bpId,vendorId ORDER BY bpId";
$process=proc_open(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick doa_manager'],[0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']],$pipes);
fwrite($pipes[0],"SET SESSION TRANSACTION READ ONLY;START TRANSACTION READ ONLY;\n".$query.";ROLLBACK;\n");fclose($pipes[0]);$raw=stream_get_contents($pipes[1]);$err=stream_get_contents($pipes[2]);fclose($pipes[1]);fclose($pipes[2]);if(proc_close($process)!==0){fwrite(STDERR,"Source calculation query failed\n");exit(1);}echo json_encode(array_map(fn($line)=>json_decode($line,true,512,JSON_THROW_ON_ERROR),array_filter(explode("\n",trim($raw)))) ,JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR),"\n";
