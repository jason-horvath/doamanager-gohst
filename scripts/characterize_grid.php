<?php
// Offline pure source behavior only: no source config/database/provider bootstrap.
$root=$argv[1]??'';if(!$root)throw new Exception('Source path required');
foreach(['FieldRegistry','MappingEngine','ValueNormalizer']as$name)require $root.'/core/GridWizard/'.$name.'.php';
$registry=new DOA\GridWizard\FieldRegistry();$normalizer=new DOA\GridWizard\ValueNormalizer();$values=[' RHR ','Right hand read','left lead','Head-on','north east','270 degrees','-45°','382.5','(1,234.56)','$0.005','-12.25','12,345.6','00123','1234','12345-6789','true','not illuminated','14 × 48','N/A',''];$cases=[];
foreach(array_column($registry->fieldList(),'name')as$field)foreach($values as$v)$cases[]=['field'=>$field,'input'=>$v,'expected'=>$normalizer->normalize($field,$v)];
$headers=[];foreach($registry->fieldList()as$f)foreach(array_merge([$f['label'],$f['name']],$f['aliases'])as$h)$headers[]=['header'=>$h,'field'=>$registry->fieldForDestination($h)];
echo json_encode(['values'=>$cases,'headers'=>$headers],JSON_PRETTY_PRINT|JSON_UNESCAPED_SLASHES);
