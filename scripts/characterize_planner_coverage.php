<?php
// Evaluate only original set/count arithmetic; no bootstrap, DB or model calls.
if ($argc !== 2) { exit(2); }
$source = file_get_contents($argv[1] . '/summaryProposal_aiPlanner.php');
if (!preg_match('/^\s*\$existingBoardIds = array_map[\s\S]*?(?=^\s*\$mapAnchors =)/m', $source, $match)) { fwrite(STDERR, "Coverage arithmetic missing\n"); exit(2); }
$cases = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);
$out = [];
foreach ($cases as $case) {
    $existingBoards = $case['existing'];
    $solverPayload = ['allocated' => $case['selected']];
    eval($match[0]);
    $out[] = $coverage;
}
echo json_encode($out, JSON_THROW_ON_ERROR);
