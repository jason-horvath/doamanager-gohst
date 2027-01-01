<?php
// Evaluate only the original pure nearby audience helper, never application bootstrap.
if ($argc !== 2) { fwrite(STDERR, "Original source directory required\n"); exit(2); }
$source = file_get_contents($argv[1] . '/summaryProposal_aiPlanner.php');
if (!preg_match('/^function aiPlannerSummaryImpressionSummary\(array \$row\): array\s*\{[\s\S]*?^\}/m', $source, $match)) { fwrite(STDERR, "Source helper missing\n"); exit(2); }
eval($match[0]);
$rows = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);
$out = array_map('aiPlannerSummaryImpressionSummary', $rows);
echo json_encode($out, JSON_THROW_ON_ERROR);
