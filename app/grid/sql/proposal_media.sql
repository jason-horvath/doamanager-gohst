WITH proposal_billboard AS MATERIALIZED (SELECT billboardId,clientInstallCost,clientProductionCost,clientRate,creativeDueToPrinter,creativeDueToVendor,id,install,production,proposalId,rowStatus,spots,status,vendorQuote FROM grid_source.proposal_billboard WHERE proposalId=$1),
proposal AS MATERIALIZED (SELECT crPercent,endDate,geopathRange,geopathRatingsBy,id,periods,startDate FROM grid_source.proposal WHERE id=$1),
billboard AS MATERIALIZED (SELECT adHeight,adLength,adWidth,address,bbRead,cancellationPolicy,city,comments,companyId,county,dailyEffectiveCirculation,description,direction,doaFourWeek,fourWeekRate,height,id,ill,isIlluminated,iuid,latitude,locationName,longitude,loopLength,marketId,maxAdvertisers,quantity,restrictions,rowStatus,shipToLocationId,state,status,tab18Plus,tab18_34,tab18_49,tab25_49,tabId,tabOOHR,typeId,unitNumber,vendorFourWeek,width,zip FROM grid_source.billboard WHERE id IN (SELECT billboardId FROM proposal_billboard)),
company AS MATERIALIZED (SELECT companyName,id FROM grid_source.company),
lu_market AS MATERIALIZED (SELECT dma,dmaShort,id,rank FROM grid_source.lu_market),
plu_states AS MATERIALIZED (SELECT abbreviation,id,state FROM grid_source.plu_states),
lu_direction AS MATERIALIZED (SELECT abbreviation,content,id FROM grid_source.lu_direction),
lu_billboardread AS MATERIALIZED (SELECT content,id FROM grid_source.lu_billboardread),
lu_advertisingtype AS MATERIALIZED (SELECT content,id,isDigital,parentId FROM grid_source.lu_advertisingtype),
lu_advertisingtypeparent AS MATERIALIZED (SELECT content,id FROM grid_source.lu_advertisingtypeparent),
location AS MATERIALIZED (SELECT address,city,id,locationName,rowStatus,state,zip FROM grid_source.location WHERE id IN (SELECT shipToLocationId FROM billboard)),
availability AS MATERIALIZED (SELECT askingPrice,billboardId,endDate,id,installationCost,marketRate,productionCost,proposalId,rowStatus,startDate FROM grid_source.availability WHERE proposalId=$1),
billboard_pop AS MATERIALIZED (SELECT billboardId,endDate,flightDateId,installCost,periodCost,productionCost,proposalId,rowStatus,spots,startDate,vendorInstallCost,vendorPeriodCost,vendorProductionCost FROM grid_source.billboard_pop WHERE proposalId=$1),
flight_date AS MATERIALIZED (SELECT endDate,id,periods,proposalId,rowStatus,startDate FROM grid_source.flight_date WHERE proposalId=$1 OR id IN (SELECT flightDateId FROM billboard_pop)),
proposal_tab AS MATERIALIZED (SELECT demoId,id,proposalId FROM grid_source.proposal_tab WHERE proposalId=$1),
geopath_demo_category AS MATERIALIZED (SELECT id,title FROM grid_source.geopath_demo_category),
billboard_tab_data AS MATERIALIZED (SELECT billboardId,demoId,frequency,geoIndex,geopathRange,geopathRatingsBy,id,reach,reachPer,rowStatus,total,trpPer FROM grid_source.billboard_tab_data WHERE billboardId IN (SELECT billboardId FROM proposal_billboard)),
primary_demo_latest AS MATERIALIZED (SELECT DISTINCT ON (btd.billboardId) btd.* FROM billboard_tab_data btd CROSS JOIN proposal p WHERE p.id=$1 AND btd.demoId=(SELECT pt.demoId FROM proposal_tab pt WHERE pt.proposalId=$1 AND pt.demoId IS NOT NULL ORDER BY pt.id ASC LIMIT 1) AND btd.rowStatus=1 AND (p.geopathRange IS NULL OR p.geopathRange=0 OR btd.geopathRange=p.geopathRange) AND (p.geopathRatingsBy IS NULL OR p.geopathRatingsBy=0 OR btd.geopathRatingsBy=p.geopathRatingsBy) ORDER BY btd.billboardId,btd.id DESC)
SELECT
                b.id AS "Billboard ID",
                b.iuid AS "IUID",
                b.unitNumber AS "Unit Number",
                grid_source.concat((b.id)::text,(' (')::text,(b.unitNumber)::text,(')')::text) AS "Billboard ID/Unit #",
                COALESCE(c.companyName, '') AS "Vendor",
                'Digital Outdoor Advertising' AS "Vendor Override - Digital Outdoor Advertising",
                'DOA' AS "Vendor Override - DOA",
                COALESCE(grid_source.nonblank(m.dmaShort), m.dma, '') AS "Market",
                m.dma AS "DMA",
                m.rank AS "Market Rank",
                b.locationName AS "Media Name",
                b.locationName AS "Location Name",
                b.address AS "Street Address",
                TRIM(grid_source.concat((COALESCE(grid_source.nonblank(b.address), grid_source.nonblank(b.locationName), ''))::text,(CASE WHEN COALESCE(grid_source.nonblank(b.city), '') <> '' THEN grid_source.concat((', ')::text,(b.city)::text) ELSE '' END)::text,(CASE WHEN COALESCE(grid_source.nonblank(s.abbreviation), '') <> '' THEN grid_source.concat((', ')::text,(s.abbreviation)::text) ELSE '' END)::text,(CASE WHEN COALESCE(grid_source.nonblank(b.zip), '') <> '' THEN grid_source.concat((' ')::text,(b.zip)::text) ELSE '' END)::text)) AS "Full Address",
                b.city AS "City",
                s.abbreviation AS "State",
                s.state AS "State Name",
                b.zip AS "Zip",
                b.county AS "County",
                b.latitude AS "Latitude",
                b.longitude AS "Longitude",
                COALESCE(dir.content, '') AS "Direction Facing",
                COALESCE(dir.abbreviation, '') AS "Facing",
                COALESCE(br.content, '') AS "Read",
                COALESCE(at.content, '') AS "Media Type",
                COALESCE(atp.content, '') AS "Media Type Parent",
                CASE WHEN at.isDigital = 1 THEN 'Digital' ELSE 'Static' END AS "Static/Digital",
                TRIM(grid_source.concat((TRIM(TRAILING '.' FROM TRIM(TRAILING '0' FROM (ROUND(COALESCE(b.height, 0) / 12, 2))::text)))::text,(CASE WHEN COALESCE(b.height, 0) > 0 OR COALESCE(b.width, 0) > 0 THEN ' x ' ELSE '' END)::text,(TRIM(TRAILING '.' FROM TRIM(TRAILING '0' FROM (ROUND(COALESCE(b.width, 0) / 12, 2))::text)))::text)) AS "Dimensions",
                ROUND(COALESCE(b.height, 0) / 12, 2) AS "Height",
                ROUND(COALESCE(b.width, 0) / 12, 2) AS "Width",
                b.adHeight AS "Pixel Height",
                b.adWidth AS "Pixel Width",
                CASE WHEN COALESCE(b.adWidth, 0) > 0 AND COALESCE(b.adHeight, 0) > 0 THEN grid_source.concat((b.adWidth)::text,('x')::text,(b.adHeight)::text) ELSE '' END AS "Resolution",
                COALESCE(primary_demo.total, b.tab18Plus, b.dailyEffectiveCirculation * 7, 0) AS "Impressions",
                CASE
                    WHEN COALESCE(primary_demo.total, 0) > 0 THEN ROUND(primary_demo.total * 4, 0)
                    WHEN COALESCE(b.tab18Plus, 0) > 0 THEN ROUND(b.tab18Plus * 4, 0)
                    WHEN COALESCE(b.dailyEffectiveCirculation, 0) > 0 THEN ROUND(b.dailyEffectiveCirculation * 28, 0)
                    ELSE NULL END AS "4-Week Impressions",
                b.dailyEffectiveCirculation AS "DEC",
                COALESCE(primary_demo.total, b.tab18Plus, 0) AS "TAB/Geopath Impressions",
                b.tab18Plus AS "Geopath 18+ Weekly Impressions",
                CASE WHEN COALESCE(b.tab18Plus, 0) > 0 THEN ROUND(b.tab18Plus * 4, 0) ELSE NULL END AS "Geopath 18+ 4-Week Impressions",
                selected_demo.demoTitle AS "Selected Geopath Demo",
                primary_demo.total AS "Selected Demo Impressions",
                CASE WHEN COALESCE(primary_demo.total, 0) > 0 THEN ROUND(primary_demo.total * 4, 0) ELSE NULL END AS "Selected Demo 4-Week Impressions",
                primary_demo.reach AS "Selected Demo Reach",
                primary_demo.reachPer AS "Selected Demo Reach Percent",
                primary_demo.frequency AS "Selected Demo Frequency",
                primary_demo.trpPer AS "Selected Demo TRP",
                primary_demo.geoIndex AS "Selected Demo Index",
                CASE WHEN COALESCE(grid_source.nonblank(b.tabId), '') = '' THEN b.dailyEffectiveCirculation * 7 ELSE NULL END AS "Weekly Non-Geopath Impressions",
                CASE WHEN COALESCE(grid_source.nonblank(b.tabId), '') = '' THEN b.dailyEffectiveCirculation * 28 ELSE NULL END AS "4-Week Non-Geopath Impressions",
                CASE WHEN COALESCE(primary_demo.total, 0) > 0 OR COALESCE(b.tab18Plus, 0) > 0 THEN 'Geopath' WHEN COALESCE(b.dailyEffectiveCirculation, 0) > 0 THEN 'DEC' ELSE '' END AS "Impressions Source",
                b.tabId AS "Geopath ID",
                b.tabOOHR AS "Geopath OOHR",
                b.tab18_34 AS "TAB 18-34",
                b.tab18_49 AS "TAB 18-49",
                b.tab25_49 AS "TAB 25-49",
                COALESCE(NULLIF(pb.clientRate, 0), ROUND(COALESCE(NULLIF(a.marketRate, 0), b.vendorFourWeek, b.fourWeekRate, pb.vendorQuote, 0) * COALESCE(NULLIF(p.crPercent, 0), 135) / 100, 2)) AS "Rate",
                COALESCE(NULLIF(pb.clientRate, 0), ROUND(COALESCE(NULLIF(a.marketRate, 0), b.vendorFourWeek, b.fourWeekRate, pb.vendorQuote, 0) * COALESCE(NULLIF(p.crPercent, 0), 135) / 100, 2)) AS "Client Rate",
                COALESCE(NULLIF(pb.clientRate, 0), ROUND(COALESCE(NULLIF(a.marketRate, 0), b.vendorFourWeek, b.fourWeekRate, pb.vendorQuote, 0) * COALESCE(NULLIF(p.crPercent, 0), 135) / 100, 2)) AS "Client Media Cost",
                COALESCE(NULLIF(p.crPercent, 0), 135) AS "Client Rate Card %",
                ROUND(COALESCE(NULLIF(pb.clientRate, 0), ROUND(COALESCE(NULLIF(a.marketRate, 0), b.vendorFourWeek, b.fourWeekRate, pb.vendorQuote, 0) * COALESCE(NULLIF(p.crPercent, 0), 135) / 100, 2)) * COALESCE(NULLIF(p.crPercent, 0), 135) / 100, 2) AS "Client Rate Card",
                assigned_costs.clientPeriodCost AS "Client Period Cost",
                pb.vendorQuote AS "Vendor Rate",
                pb.vendorQuote AS "Vendor Quote",
                pb.vendorQuote AS "Vendor Media Cost",
                assigned_costs.vendorPeriodCost AS "Vendor Period Cost",
                COALESCE(a.marketRate, b.vendorFourWeek, b.fourWeekRate, pb.vendorQuote, 0) AS "Rate Card",
                b.fourWeekRate AS "Four Week Rate",
                b.doaFourWeek AS "DOA Four Week Rate",
                b.vendorFourWeek AS "Vendor Four Week Rate",
                CASE WHEN COALESCE(pb.clientProductionCost, 0) > 0 THEN pb.clientProductionCost ELSE pb.production END AS "Production Cost",
                CASE WHEN COALESCE(pb.clientInstallCost, 0) > 0 THEN pb.clientInstallCost ELSE pb.install END AS "Install Cost",
                pb.clientProductionCost AS "Client Production Cost",
                pb.clientInstallCost AS "Client Install Cost",
                pb.production AS "Vendor Production Cost",
                pb.install AS "Vendor Install Cost",
                a.productionCost AS "Availability Production Cost",
                a.installationCost AS "Availability Install Cost",
                a.askingPrice AS "Availability Asking Price",
                a.marketRate AS "Availability Market Rate",
                assigned_costs.productionCost AS "Flight Production Cost",
                assigned_costs.installCost AS "Flight Install Cost",
                assigned_costs.vendorProductionCost AS "Flight Vendor Production Cost",
                assigned_costs.vendorInstallCost AS "Flight Vendor Install Cost",
                assigned_costs.spots AS "Flight Spots",
                grid_source.date_format(pb.creativeDueToPrinter, '%c/%e/%Y') AS "Creative Due To Printer",
                grid_source.date_format(pb.creativeDueToVendor, '%c/%e/%Y') AS "Creative Due To Vendor",
                CASE WHEN b.isIlluminated = 1 OR b.ill > 0 THEN 'Yes' WHEN b.isIlluminated = 2 THEN 'No' ELSE '' END AS "Illumination",
                b.ill AS "Illumination Value",
                b.adLength AS "Spot Length",
                b.loopLength AS "Loop Length",
                CASE WHEN b.adLength > 0 OR b.loopLength > 0 THEN grid_source.concat((b.adLength)::text,(' / ')::text,(b.loopLength)::text) ELSE '' END AS "Ad Length / Loop Length",
                pb.spots AS "Spots",
                b.maxAdvertisers AS "Max Advertisers",
                CASE WHEN COALESCE(b.quantity, 0) > 0 THEN b.quantity ELSE 1 END AS "Quantity",
                1 AS "Face Count",
                b.description AS "Description",
                b.restrictions AS "Restrictions",
                CASE WHEN TRIM(LOWER(COALESCE(b.restrictions, ''))) = 'no restrictions' OR COALESCE(grid_source.nonblank(b.restrictions), '') = '' THEN 'N' ELSE 'Y' END AS "Has Restrictions",
                b.cancellationPolicy AS "Cancellation Policy",
                b.comments AS "Comments",
                CASE WHEN COALESCE(b.tab18Plus, 0) > 0 THEN ROUND((COALESCE(b.vendorFourWeek, b.fourWeekRate, 0) / b.tab18Plus) * 1000, 2) ELSE NULL END AS "CPM",
                CASE WHEN b.status = 1 THEN 'Active' WHEN b.status = 2 THEN 'Inactive' ELSE '' END AS "Status",
                grid_source.concat(('https://doamanager.com/generateSpecSheets.php?billboardId=')::text,(b.id)::text) AS "Spec Sheet URL",
                '' AS "Image URL",
                '' AS "Notes",
                COALESCE(assigned_dates.startDate, proposal_dates.startDate, grid_source.date_format(p.startDate, '%c/%e/%Y')) AS "Flight Start",
                COALESCE(assigned_dates.endDate, proposal_dates.endDate, grid_source.date_format(p.endDate, '%c/%e/%Y')) AS "Flight End",
                COALESCE(assigned_dates.flightDates, proposal_dates.flightDates, grid_source.concat((grid_source.date_format(p.startDate, '%c/%e/%Y'))::text,(' - ')::text,(grid_source.date_format(p.endDate, '%c/%e/%Y'))::text)) AS "Flight Dates",
                COALESCE(assigned_dates.startDate, proposal_dates.startDate, grid_source.date_format(p.startDate, '%c/%e/%Y')) AS "Vendor Start Date",
                COALESCE(assigned_dates.endDate, proposal_dates.endDate, grid_source.date_format(p.endDate, '%c/%e/%Y')) AS "Vendor End Date",
                COALESCE(assigned_dates.startDateIso, proposal_dates.startDateIso, grid_source.date_format(p.startDate, '%Y-%m-%d')) AS "Vendor Start Date ISO",
                COALESCE(assigned_dates.endDateIso, proposal_dates.endDateIso, grid_source.date_format(p.endDate, '%Y-%m-%d')) AS "Vendor End Date ISO",
                COALESCE(assigned_dates.startDateAbbrev, proposal_dates.startDateAbbrev, grid_source.date_format(p.startDate, '%b %e, %Y')) AS "Vendor Start Date Abbrev Month",
                COALESCE(assigned_dates.endDateAbbrev, proposal_dates.endDateAbbrev, grid_source.date_format(p.endDate, '%b %e, %Y')) AS "Vendor End Date Abbrev Month",
                COALESCE(assigned_dates.startDateFull, proposal_dates.startDateFull, grid_source.date_format(p.startDate, '%M %e, %Y')) AS "Vendor Start Date Full Month",
                COALESCE(assigned_dates.endDateFull, proposal_dates.endDateFull, grid_source.date_format(p.endDate, '%M %e, %Y')) AS "Vendor End Date Full Month",
                grid_source.date_format(a.startDate, '%c/%e/%Y') AS "Availability Start Date",
                grid_source.date_format(a.endDate, '%c/%e/%Y') AS "Availability End Date",
                grid_source.date_format(p.startDate, '%c/%e/%Y') AS "Proposal Start Date",
                grid_source.date_format(p.endDate, '%c/%e/%Y') AS "Proposal End Date",
                COALESCE(assigned_dates.periods, proposal_dates.periods, p.periods::text) AS "Periods",
                '4-week' AS "Cycle Type",
                '' AS "Total Net Media Cost",
                '' AS "Agency Fee",
                '' AS "Tax",
                '' AS "Total Program Cost",
                '' AS "Orion Eligible (Y/N)",
                CASE
                    WHEN at.isDigital = 1 THEN 'production@digitaloutdooradvertising.com'
                    WHEN COALESCE(grid_source.nonblank(shipLoc.address), '') <> '' THEN TRIM(grid_source.concat((COALESCE(grid_source.nonblank(shipLoc.locationName), ''))::text,(CASE WHEN COALESCE(grid_source.nonblank(shipLoc.locationName), '') <> '' THEN ', ' ELSE '' END)::text,(shipLoc.address)::text,(CASE WHEN COALESCE(grid_source.nonblank(shipLoc.city), '') <> '' THEN grid_source.concat((', ')::text,(shipLoc.city)::text) ELSE '' END)::text,(CASE WHEN COALESCE(grid_source.nonblank(shipState.abbreviation), '') <> '' THEN grid_source.concat((', ')::text,(shipState.abbreviation)::text) ELSE '' END)::text,(CASE WHEN COALESCE(grid_source.nonblank(shipLoc.zip), '') <> '' THEN grid_source.concat((' ')::text,(shipLoc.zip)::text) ELSE '' END)::text))
                    ELSE ''
                END AS "Ship To",
                CASE
                    WHEN at.isDigital = 1 THEN 'production@digitaloutdooradvertising.com'
                    WHEN COALESCE(grid_source.nonblank(shipLoc.address), '') <> '' THEN TRIM(grid_source.concat((COALESCE(grid_source.nonblank(shipLoc.locationName), ''))::text,(CASE WHEN COALESCE(grid_source.nonblank(shipLoc.locationName), '') <> '' THEN ', ' ELSE '' END)::text,(shipLoc.address)::text,(CASE WHEN COALESCE(grid_source.nonblank(shipLoc.city), '') <> '' THEN grid_source.concat((', ')::text,(shipLoc.city)::text) ELSE '' END)::text,(CASE WHEN COALESCE(grid_source.nonblank(shipState.abbreviation), '') <> '' THEN grid_source.concat((', ')::text,(shipState.abbreviation)::text) ELSE '' END)::text,(CASE WHEN COALESCE(grid_source.nonblank(shipLoc.zip), '') <> '' THEN grid_source.concat((' ')::text,(shipLoc.zip)::text) ELSE '' END)::text))
                    ELSE ''
                END AS "Shipping Address",
                shipLoc.address AS "Ship To Street",
                shipLoc.locationName AS "Ship To Location Name",
                shipLoc.city AS "Ship To City",
                shipState.abbreviation AS "Ship To State",
                shipLoc.zip AS "Ship To Zip",
                grid_source.concat((b.latitude)::text,(' / ')::text,(b.longitude)::text) AS "Latitude / Longitude"
             FROM proposal_billboard pb
             JOIN proposal p ON p.id = pb.proposalId
             JOIN billboard b ON b.id = pb.billboardId AND b.rowStatus = 1
             LEFT JOIN company c ON c.id = b.companyId
             LEFT JOIN lu_market m ON m.id = b.marketId
             LEFT JOIN plu_states s ON s.id = b.state
             LEFT JOIN lu_direction dir ON dir.id = b.direction
             LEFT JOIN lu_billboardread br ON br.id = b.bbRead
             LEFT JOIN lu_advertisingtype at ON at.id = b.typeId
             LEFT JOIN lu_advertisingtypeparent atp ON atp.id = at.parentId
             LEFT JOIN location shipLoc ON shipLoc.id = b.shipToLocationId AND shipLoc.rowStatus = 1
             LEFT JOIN plu_states shipState ON shipState.id = shipLoc.state
             LEFT JOIN (
                SELECT a.*
                  FROM availability a
                  JOIN (
                    SELECT MAX(id) AS id
                      FROM availability
                     WHERE proposalId=$1
                       AND rowStatus = 1
                     GROUP BY billboardId
                  ) latest_availability ON latest_availability.id = a.id
             ) a ON a.billboardId = pb.billboardId
             LEFT JOIN (
                SELECT bp.proposalId,
                       bp.billboardId,
                       grid_source.date_format(MIN(COALESCE(grid_source.valid_date(bp.startDate), fd.startDate)), '%c/%e/%Y') AS startDate,
                       grid_source.date_format(MAX(COALESCE(grid_source.valid_date(bp.endDate), fd.endDate)), '%c/%e/%Y') AS endDate,
                       grid_source.date_format(MIN(COALESCE(grid_source.valid_date(bp.startDate), fd.startDate)), '%Y-%m-%d') AS startDateIso,
                       grid_source.date_format(MAX(COALESCE(grid_source.valid_date(bp.endDate), fd.endDate)), '%Y-%m-%d') AS endDateIso,
                       grid_source.date_format(MIN(COALESCE(grid_source.valid_date(bp.startDate), fd.startDate)), '%b %e, %Y') AS startDateAbbrev,
                       grid_source.date_format(MAX(COALESCE(grid_source.valid_date(bp.endDate), fd.endDate)), '%b %e, %Y') AS endDateAbbrev,
                       grid_source.date_format(MIN(COALESCE(grid_source.valid_date(bp.startDate), fd.startDate)), '%M %e, %Y') AS startDateFull,
                       grid_source.date_format(MAX(COALESCE(grid_source.valid_date(bp.endDate), fd.endDate)), '%M %e, %Y') AS endDateFull,
                       grid_source.flight_dates(array_agg(DISTINCT jsonb_build_array(COALESCE(grid_source.valid_date(bp.startDate), fd.startDate),COALESCE(grid_source.valid_date(bp.endDate), fd.endDate)))) AS flightDates,
                       array_to_string(array_agg(DISTINCT fd.periods ORDER BY fd.periods), E'\n') AS periods
                  FROM billboard_pop bp
                  LEFT JOIN flight_date fd ON fd.id = bp.flightDateId
                 WHERE bp.proposalId=$1
                   AND bp.rowStatus = 1
                 GROUP BY bp.proposalId, bp.billboardId
             ) assigned_dates ON assigned_dates.proposalId = pb.proposalId AND assigned_dates.billboardId = pb.billboardId
             LEFT JOIN (
                SELECT bp.proposalId,
                       bp.billboardId,
                       array_to_string(array_agg(DISTINCT bp.periodCost ORDER BY bp.periodCost), E'\n') AS clientPeriodCost,
                       array_to_string(array_agg(DISTINCT bp.vendorPeriodCost ORDER BY bp.vendorPeriodCost), E'\n') AS vendorPeriodCost,
                       array_to_string(array_agg(DISTINCT bp.productionCost ORDER BY bp.productionCost), E'\n') AS productionCost,
                       array_to_string(array_agg(DISTINCT bp.installCost ORDER BY bp.installCost), E'\n') AS installCost,
                       array_to_string(array_agg(DISTINCT bp.vendorProductionCost ORDER BY bp.vendorProductionCost), E'\n') AS vendorProductionCost,
                       array_to_string(array_agg(DISTINCT bp.vendorInstallCost ORDER BY bp.vendorInstallCost), E'\n') AS vendorInstallCost,
                       array_to_string(array_agg(DISTINCT bp.spots ORDER BY bp.spots), E'\n') AS spots
                  FROM billboard_pop bp
                 WHERE bp.proposalId=$1
                   AND bp.rowStatus = 1
                 GROUP BY bp.proposalId, bp.billboardId
             ) assigned_costs ON assigned_costs.proposalId = pb.proposalId AND assigned_costs.billboardId = pb.billboardId
             LEFT JOIN (
                SELECT fd.proposalId,
                       grid_source.date_format(MIN(fd.startDate), '%c/%e/%Y') AS startDate,
                       grid_source.date_format(MAX(fd.endDate), '%c/%e/%Y') AS endDate,
                       grid_source.date_format(MIN(fd.startDate), '%Y-%m-%d') AS startDateIso,
                       grid_source.date_format(MAX(fd.endDate), '%Y-%m-%d') AS endDateIso,
                       grid_source.date_format(MIN(fd.startDate), '%b %e, %Y') AS startDateAbbrev,
                       grid_source.date_format(MAX(fd.endDate), '%b %e, %Y') AS endDateAbbrev,
                       grid_source.date_format(MIN(fd.startDate), '%M %e, %Y') AS startDateFull,
                       grid_source.date_format(MAX(fd.endDate), '%M %e, %Y') AS endDateFull,
                       grid_source.flight_dates(array_agg(DISTINCT jsonb_build_array(fd.startDate,fd.endDate))) AS flightDates,
                       array_to_string(array_agg(DISTINCT fd.periods ORDER BY fd.periods), E'\n') AS periods
                  FROM flight_date fd
                 WHERE fd.proposalId=$1
                   AND fd.rowStatus = 1
                 GROUP BY fd.proposalId
             ) proposal_dates ON proposal_dates.proposalId = pb.proposalId
             LEFT JOIN (
                SELECT pt.proposalId, pt.demoId, d.title AS demoTitle
                  FROM proposal_tab pt
                  LEFT JOIN geopath_demo_category d ON d.id = pt.demoId
                 WHERE pt.proposalId=$1
                   AND pt.demoId IS NOT NULL
                 ORDER BY pt.id ASC
                 LIMIT 1
             ) selected_demo ON selected_demo.proposalId = pb.proposalId
             LEFT JOIN primary_demo_latest primary_demo ON primary_demo.billboardId=b.id
             WHERE pb.proposalId = $1
               AND pb.rowStatus = 1
               AND pb.status = 1
             ORDER BY m.dmaShort ASC, at.isDigital ASC, at.content ASC, b.unitNumber ASC, pb.id ASC
