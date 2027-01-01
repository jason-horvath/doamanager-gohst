<?php
error_reporting(E_ERROR|E_PARSE);
// Capture original one-sheet selection SQL before its asset/cache write loop.
if(PHP_SAPI!=='cli')exit(1);$root=$argv[1]??'';$campaign=(int)($argv[2]??0);if(!$root||$campaign<=0)exit(2);
class CapturedSelection extends Exception{}
class PDFReadDB {
 public $captured=[]; public $captureSelection=true;
 function getRows($sql){
 if(!preg_match('/^\s*SELECT\b/i',$sql)||str_contains($sql,';'))throw new RuntimeException('SELECT only');
 $p=proc_open(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --xml --quick --default-character-set=utf8mb4 doa_manager'],[0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']],$pipes);
 fwrite($pipes[0],'SET SESSION TRANSACTION READ ONLY;START TRANSACTION READ ONLY;'.$sql.';ROLLBACK;');fclose($pipes[0]);$xml=stream_get_contents($pipes[1]);fclose($pipes[1]);fclose($pipes[2]);if(proc_close($p)!==0)throw new RuntimeException('Source read failed');$out=[];foreach(simplexml_load_string($xml)->row as$row){$r=[];foreach($row->field as$f)$r[(string)$f['name']]=(string)$f;$out[]=$r;}
 if($this->captureSelection&&str_contains($sql,'FROM billboard b')){$this->captured=$out;throw new CapturedSelection();}return$out;
 }
}
function methods($file,$names){$tokens=token_get_all(file_get_contents($file));$result='';for($i=0;$i<count($tokens);$i++){if(!is_array($tokens[$i])||$tokens[$i][0]!==T_FUNCTION)continue;for($j=$i+1;$j<count($tokens);$j++){if(is_array($tokens[$j])&&$tokens[$j][0]===T_STRING){$name=$tokens[$j][1];break;}}if(!in_array($name,$names,true))continue;$code='';$depth=0;$opened=false;for($j=$i;$j<count($tokens);$j++){$t=$tokens[$j];$code.=is_array($t)?$t[1]:$t;if(is_array($t)&&in_array($t[0],[T_CURLY_OPEN,T_DOLLAR_OPEN_CURLY_BRACES]))$depth++;if(!is_array($t)){if($t==='{'){$depth++;$opened=true;}elseif($t==='}'&&--$depth===0&&$opened)break;}}$result.='public static '.$code."\n";$i=$j;}return$result;}
$mapMethods=methods($root.'/includes/class/class.proposal.php',['createMarketMaps']);
$stop=strpos($mapMethods,'$logo = (isset($b');if($stop===false)throw new RuntimeException('Map calculation boundary moved');
$mapMethods=substr($mapMethods,0,$stop).'return ["boards"=>$distanceCalc??[],"targets"=>array_values($mapLocationArr??[]),"excluded"=>$excludedLocations];} return []; }';
eval('class SourceDistance {'.methods($root.'/includes/inc.functions.php',['toDistance']).'}');
function toDistance($a,$b,$c,$d,$unit=null){return SourceDistance::toDistance($a,$b,$c,$d,$unit);}
function createMapPin(...$v){return 'verification-marker';}
class Company {function __construct($id){}}
class Contact {function __construct($id){}}
eval('class Proposal {private $data;function __construct($id){global $db;$this->data=$db->getRows("SELECT * FROM proposal WHERE id=".(int)$id)[0];}function __get($key){return $this->data[$key]??null;}const BILLBOARD_ID_DISPLAY_BOTH="both",BILLBOARD_ID_DISPLAY_ID="id",BILLBOARD_ID_DISPLAY_UNIT_NUMBER="unitNumber";'.methods($root.'/includes/class/class.proposal.php',['getProposalSortOrder','formatBillboardIdentifier','normalizeBillboardIdDisplayFormat','getBillboardIdDisplayFormatOptions']).$mapMethods.'}');
eval('class Billboard {'.methods($root.'/includes/class/class.billboard.php',['getOneSheets']).'}');$db=new PDFReadDB();$out=[];
foreach([false,true]as$map){try{Billboard::getOneSheets($campaign,$map?'true':false);}catch(CapturedSelection$e){}$out[$map?'with_map_only':'selected']=array_map(fn($r)=>['id'=>(int)$r['id'],'market_id'=>(int)$r['marketId'],'number'=>$r['unitNumber'],'identifiers'=>array_map(fn($f)=>Proposal::formatBillboardIdentifier($r['id'],$r['unitNumber'],$f),['both','id','unitNumber'])],$db->captured);}
$out['distance_samples']=array_map(fn($p)=>['points'=>$p,'miles'=>SourceDistance::toDistance(...$p)],[[40,-75,40.001,-75],[40,-75,35,-80],[10,170,10,-170]]);
if(($argv[3]??'')==='maps'){$db->captureSelection=false;$out['map_calculations']=Proposal::createMarketMaps($campaign,0,'both');}
echo json_encode($out,JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR),"\n";
