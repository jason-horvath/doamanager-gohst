<?php
// The original PHP SQL runs against transaction-local CTE fixtures. No writes,
// temporary tables, source configuration or application handlers are executed.
class DBObject{}
define('IS_AGENCY',false);require $argv[1].'/includes/class/class.sql.php';
$out=[];
foreach([1,2,4,5] as $billing){
$statement=new SQL('proposal_billing',['v_billingPerDiem'=>'v_billingPerDiem_hold_and_job']);
$fixture=<<<SQL
WITH proposal AS (SELECT 1 id,NULL dateToContract,1 clientId,2 agencyId,1 userId,0 numBB10,0 numBB50,0 numBB75,0 numBB100,0 strength,0 plantId,2 status,1 jobStatus,$billing billingTypeId),
flight_date AS (SELECT 1 id,1 proposalId,CAST('2027-01-01' AS DATE) startDate,CAST('2027-02-04' AS DATE) endDate,1.25 periods,1 rowStatus,1 isBillable),
billboard_pop AS (SELECT 1 id,1 proposalId,1 rowStatus,1 flightDateId,1 creativeId,1 billboardId,1 spots,0.8 vendorSpots,1.5 clientSpots,8.11 installCost,9.13 productionCost,12.50 vendorInstallCost,31.11111275 vendorProductionCost,33.333331 vendorPeriodCost,61.27 periodCost,NULL agencyBillingId,0 thirdPartyPrinter,1 displayZeroMediaCost,7 quantity),
billboard AS (SELECT 1 id,3 companyId,'UNIT-1' unitNumber),
proposal_billboard AS (SELECT 1 id,1 billboardId,1 proposalId,1 status,1 rowStatus),
sequence_table AS (SELECT 1 id UNION ALL SELECT 2 UNION ALL SELECT 3),
v_billingPerDiem_hold_and_job AS (SELECT * FROM doa_manager.v_billingPerDiem_hold_and_job WHERE false),
insertion_order_custom_line_items AS (SELECT * FROM doa_manager.insertion_order_custom_line_items WHERE false)
SQL;
$query=$fixture." SELECT JSON_OBJECT('billing',".$billing.",'vendor',CAST(SUM(vendorCurrentlyDue) AS CHAR),'client',CAST(SUM(clientCurrentlyDue) AS CHAR)) FROM (".$statement->sql.") original WHERE proposalId=1";
$process=proc_open(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick doa_manager'],[0=>['pipe','r'],1=>['pipe','w'],2=>['pipe','w']],$pipes);fwrite($pipes[0],"SET SESSION TRANSACTION READ ONLY;START TRANSACTION READ ONLY;\n".$query.";ROLLBACK;\n");fclose($pipes[0]);$raw=stream_get_contents($pipes[1]);$error=stream_get_contents($pipes[2]);fclose($pipes[1]);fclose($pipes[2]);if(proc_close($process)!==0){fwrite(STDERR,"Original financial fixture failed: ".$error);exit(1);}$out[]=json_decode(trim($raw),true,512,JSON_THROW_ON_ERROR);
}
echo json_encode($out,JSON_PRETTY_PRINT|JSON_THROW_ON_ERROR),"\n";
