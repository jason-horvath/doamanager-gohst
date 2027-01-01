<?php
// Invoke only pure read methods from the actual source classes. The proxy
// refuses non-SELECT SQL and uses a read-only transaction in the source DB.
if (PHP_SAPI !== 'cli') exit(1);
class DBObject {}
$root=$argv[1]??'';
if (!is_file($root.'/includes/class/class.document.php')) throw new RuntimeException('Source required');
class DocumentReadProxy {
 public function getRows($sql) {
  if (!preg_match('/^\s*SELECT\b/i',$sql)||str_contains($sql,';')) throw new RuntimeException('Read query only');
  $query="SET SESSION TRANSACTION READ ONLY; START TRANSACTION WITH CONSISTENT SNAPSHOT; SELECT JSON_OBJECT('id',q.id) FROM ($sql) q; ROLLBACK;";
  $command=['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager'];
  $pipes=[];$process=proc_open($command,[0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']],$pipes);fwrite($pipes[0],$query);fclose($pipes[0]);$out=stream_get_contents($pipes[1]);fclose($pipes[1]);$err=stream_get_contents($pipes[2]);fclose($pipes[2]);if(proc_close($process)!==0)throw new RuntimeException('Source read failed');
  return array_map(fn($line)=>json_decode($line,true,512,JSON_THROW_ON_ERROR),array_filter(explode("\n",trim($out))));
 }
}
require $root.'/includes/class/class.document.php';
require $root.'/includes/class/class.documentLookup.php';
$db=new DocumentReadProxy();$result=[];
foreach([29624,15577] as $campaign){
 foreach(['campaign'=>DocumentLookup::getDocuments(2,$campaign),'included'=>DocumentLookup::getDocuments(2,$campaign,true),'shared'=>Document::getProposalSharedDocuments($campaign)]as$key=>$rows){$ids=array_column($rows,'id');sort($ids);$result[(string)$campaign][$key]=$ids;}
}
echo json_encode($result,JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR)."\n";
