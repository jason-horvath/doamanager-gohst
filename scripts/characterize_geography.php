<?php
// Execute the original read-only geography repository directly, without booting
// the PHP app, invoking providers, or running any source import/write workflow.
if(PHP_SAPI!=='cli')exit(1);
require $argv[1].'/core/Geography/BoundaryDisplay.php';
require $argv[1].'/core/Geography/AreaRepository.php';
$pdo=new PDO('mysql:host=127.0.0.1;port='.getenv('DOA_SOURCE_MAP_PORT').';dbname=doa_map_data;charset=utf8mb4','root',getenv('DOA_SOURCE_MAP_PASSWORD'),[PDO::ATTR_ERRMODE=>PDO::ERRMODE_EXCEPTION]);
$pdo->exec('SET SESSION TRANSACTION READ ONLY');$pdo->exec('START TRANSACTION WITH CONSISTENT SNAPSHOT');
try{
 $repo=new DOA\Geography\AreaRepository($pdo);$cases=[];
 foreach([[1,['88011'],2.0],[2,['88011'],2.0],[2,['10001','10002'],1.0]] as [$dataset,$codes,$border]){
  $start=microtime(true);$neighbors=$repo->surroundingZips($dataset,$codes,$border);$areas=$repo->areas($dataset,'zip',$codes);$points=[];
  foreach($areas as$area){foreach([0.5,1.01]as$fraction){$points[]=['billboardId'=>count($points)+1,'latitude'=>round(((float)$area['min_lat']+(float)$area['max_lat'])/2,8),'longitude'=>round((float)$area['min_lng']+((float)$area['max_lng']-(float)$area['min_lng'])*$fraction,8)];}}
  $distances=$repo->distances($points,$areas,500);$cases[]=['dataset_id'=>$dataset,'codes'=>$codes,'border_miles'=>$border,'neighbors'=>array_map(fn($f)=>['code'=>$f['properties']['code'],'distance_miles'=>$f['properties']['distanceToTargetBoundaryMiles'],'target_zip_codes'=>$f['properties']['targetZipCodes']],$neighbors['features']),'display'=>$neighbors['display'],'points'=>$points,'distances'=>$distances,'source_ms'=>round((microtime(true)-$start)*1000,2)];
 }
 echo json_encode(['cases'=>$cases],JSON_THROW_ON_ERROR|JSON_PRETTY_PRINT)."\n";
}finally{$pdo->rollBack();}
