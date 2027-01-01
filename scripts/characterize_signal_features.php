<?php
// Pure original feature extraction only: no app bootstrap, database or provider.
if(PHP_SAPI!=='cli')exit(1);
require $argv[1].'/core/AI/Http/HttpClient.php';
require $argv[1].'/core/AI/Signal/BoardRankerClient.php';
$input=json_decode(stream_get_contents(STDIN),true,512,JSON_THROW_ON_ERROR);
$class=new ReflectionClass(DOA\AI\Signal\BoardRankerClient::class);$client=$class->newInstanceWithoutConstructor();
$class->getProperty('zipCentroidCache')->setValue($client,$input['centroid_cache']);
$method=$class->getMethod('featuresFor');$features=[];
foreach($input['rows']as$row)$features[]=$method->invoke($client,$row,$input['plan']);
$features=$class->getMethod('withMarketRelativeFeatures')->invoke($client,$features,$input['rows']);
echo json_encode($features,JSON_THROW_ON_ERROR)."\n";
