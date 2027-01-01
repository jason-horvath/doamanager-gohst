<?php
// Execute only the original read helpers in a read-only source transaction.
// Output is private fixture data; aggregate verification must omit row payloads.
if (PHP_SAPI !== 'cli') exit(1);
class DBObject { public $id; }
class ProposalBillboard { const STATUS_MEDIA_ADDED = 1; }
$root = $argv[1] ?? '';
$campaign = filter_var($argv[2] ?? '', FILTER_VALIDATE_INT);
if (!$campaign || $campaign < 1 || !is_file($root . '/includes/class/class.proposal.php')) throw new RuntimeException('Source and campaign required');
class ConfirmationReadProxy {
    public function getRows($sql) {
        if (!preg_match('/^\s*SELECT\b/i', $sql) || str_contains($sql, ';')) throw new RuntimeException('Read query only');
        $query = "SET SESSION TRANSACTION READ ONLY; START TRANSACTION WITH CONSISTENT SNAPSHOT; SELECT JSON_OBJECT('assignment',q.bpId,'unit',q.billboardId,'start',q.startDate,'end',q.endDate,'cost',q.vendorPeriodCost,'digital',q.isDigital,'width',q.adWidth,'height',q.adHeight,'bleed_width',q.bleedWidth,'bleed_height',q.bleedHeight) FROM ($sql)q; ROLLBACK;";
        $command = ['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager'];
        $pipes = [];
        $process = proc_open($command, [0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']], $pipes);
        fwrite($pipes[0], $query); fclose($pipes[0]);
        $out = stream_get_contents($pipes[1]); fclose($pipes[1]);
        stream_get_contents($pipes[2]); fclose($pipes[2]);
        if (proc_close($process) !== 0) throw new RuntimeException('Source read failed');
        return array_map(fn($line)=>json_decode($line,true,512,JSON_THROW_ON_ERROR), array_filter(explode("\n",trim($out))));
    }
}
require $root . '/includes/class/class.proposal.php';
$db = new ConfirmationReadProxy();
$proposal = (new ReflectionClass(Proposal::class))->newInstanceWithoutConstructor();
$proposal->id = $campaign;
echo json_encode($proposal->getHoldBillboards(), JSON_THROW_ON_ERROR) . "\n";
