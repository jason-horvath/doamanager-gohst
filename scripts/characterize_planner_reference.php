<?php
// Read only the original constants. No application bootstrap or SQL execution.
if ($argc !== 2) { exit(2); }
$core = file_get_contents($argv[1] . '/core/AI/Agent/CampaignPlannerAgent.php');
$ui = file_get_contents($argv[1] . '/summaryProposal_aiPlanner.php');
if (!preg_match('/private const LEGACY_BIG3_COMPANY_IDS\s*=\s*(\[[\s\S]*?\]);/', $core, $ids) || !preg_match('/const AI_PLANNER_BIG3_COMPANY_NAME_PREFIXES\s*=\s*(\[[\s\S]*?\]);/', $ui, $prefixes)) { exit(2); }
eval('$originalIds = ' . $ids[1] . ';');
eval('$originalPrefixes = ' . $prefixes[1] . ';');
sort($originalIds);
echo json_encode(['ids'=>$originalIds,'prefixes'=>$originalPrefixes], JSON_THROW_ON_ERROR);
