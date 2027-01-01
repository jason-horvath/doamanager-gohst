<?php
// Pure original distance helper only; no legacy application bootstrap or writes.
if(PHP_SAPI!=='cli')exit(1);
$source=file_get_contents(($argv[1]??'').'/includes/inc.functions.php');
if(!preg_match('/function toDistance\([^\n]*\)\s*\n\{[\s\S]*?\n\}/',$source,$match))throw new RuntimeException('Original distance helper missing');
eval($match[0]);$cases=json_decode(stream_get_contents(STDIN),true,512,JSON_THROW_ON_ERROR);$out=[];foreach($cases as$c)$out[]=toDistance(...$c);echo json_encode($out,JSON_THROW_ON_ERROR);
