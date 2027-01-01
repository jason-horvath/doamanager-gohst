<?php
// Execute only the source's pure coverage helpers. This file never boots the
// legacy app or runs its mutation handlers. Source queries are forced read-only.
$source=$argv[1]??'';$campaign=(int)($argv[2]??0);if(!$source||$campaign<=0)exit(2);
$tokens=token_get_all(file_get_contents($source));$count=count($tokens);
for($i=0;$i<$count;$i++){
 if(!is_array($tokens[$i])||$tokens[$i][0]!==T_FUNCTION)continue;
 $name='';for($j=$i+1;$j<$count;$j++){if(is_array($tokens[$j])&&$tokens[$j][0]===T_STRING){$name=$tokens[$j][1];break;}}
 if(!str_starts_with($name,'proposalMediaCoverage')&&$name!=='getProposalMediaFlightCoverageData')continue;
 $code='';$depth=0;$opened=false;
 for($j=$i;$j<$count;$j++){$token=$tokens[$j];$text=is_array($token)?$token[1]:$token;$code.=$text;if(is_array($token)&&in_array($token[0],[T_CURLY_OPEN,T_DOLLAR_OPEN_CURLY_BRACES],true))$depth++;if(!is_array($token)){if($text==='{'){$depth++;$opened=true;}elseif($text==='}'){$depth--;if($opened&&$depth===0)break;}}}
 eval($code);$i=$j;
}
class SourceReadOnlyDB{
 function getRows($query){
  $command=['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --xml --quick --default-character-set=utf8mb4 doa_manager'];
  $process=proc_open($command,[0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']],$pipes);fwrite($pipes[0],"SET SESSION TRANSACTION READ ONLY; START TRANSACTION READ ONLY;\n".$query.";ROLLBACK;\n");fclose($pipes[0]);$xml=stream_get_contents($pipes[1]);$err=stream_get_contents($pipes[2]);fclose($pipes[1]);fclose($pipes[2]);if(proc_close($process)!==0)throw new RuntimeException('Source read-only coverage query failed');
  $result=simplexml_load_string($xml);$out=[];if(!$result)return $out;foreach($result->row as $row){$v=[];foreach($row->field as $field){$v[(string)$field['name']]=(string)$field;}$out[]=$v;}return $out;
 }
 function getRow($query){return $this->getRows($query)[0]??null;}
}
date_default_timezone_set('America/New_York');$db=new SourceReadOnlyDB();$proposal=$db->getRow('SELECT campaignName,startDate,endDate FROM proposal WHERE id='.$campaign);
echo json_encode(getProposalMediaFlightCoverageData($campaign,$proposal),JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR),"\n";
