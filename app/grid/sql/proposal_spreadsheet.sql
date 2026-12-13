WITH availability AS MATERIALIZED (SELECT advertisingTypeDesc,askingPrice,available,billboardId,endDate,id,installationCost,marketRate,notes,productionCost,proposalId,rowStatus,spots,startDate,vendorNotes FROM grid_source.availability WHERE proposalId=$1),
proposal AS MATERIALIZED (SELECT crPercent,endDate,geopathRange,geopathRatingsBy,id,periods,startDate FROM grid_source.proposal WHERE id=$1),
billboard AS MATERIALIZED (SELECT adHeight,adLength,adWidth,address,bbRead,cancellationPolicy,city,comments,companyId,county,customSpecsheetId,dailyEffectiveCirculation,description,direction,doaFourWeek,externalImageURL,fourWeekRate,height,id,ill,imageId,isIlluminated,iuid,latitude,locationName,longitude,loopLength,marketId,maxAdvertisers,motion,oneSheetId,quantity,restrictions,rowStatus,shipToLocationId,state,tab18Plus,tab18_34,tab18_49,tab25_49,tabId,tabOOHR,typeId,unitNumber,vendorFourWeek,width,zip FROM grid_source.billboard WHERE id IN (SELECT billboardId FROM availability)),
company AS MATERIALIZED (SELECT companyName,id FROM grid_source.company),
lu_market AS MATERIALIZED (SELECT dma,dmaShort,id,rank FROM grid_source.lu_market),
plu_states AS MATERIALIZED (SELECT abbreviation,id,state FROM grid_source.plu_states),
lu_direction AS MATERIALIZED (SELECT abbreviation,content,id FROM grid_source.lu_direction),
lu_billboardread AS MATERIALIZED (SELECT content,id FROM grid_source.lu_billboardread),
lu_advertisingtype AS MATERIALIZED (SELECT content,id,isDigital,parentId FROM grid_source.lu_advertisingtype),
lu_advertisingtypeparent AS MATERIALIZED (SELECT content,id FROM grid_source.lu_advertisingtypeparent),
document AS MATERIALIZED (SELECT document,id,rowStatus FROM grid_source.document WHERE id IN (SELECT imageId FROM billboard UNION SELECT oneSheetId FROM billboard UNION SELECT customSpecsheetId FROM billboard)),
location AS MATERIALIZED (SELECT address,city,id,locationName,rowStatus,state,zip FROM grid_source.location WHERE id IN (SELECT shipToLocationId FROM billboard)),
proposal_tab AS MATERIALIZED (SELECT demoId,id,proposalId FROM grid_source.proposal_tab WHERE proposalId=$1),
geopath_demo_category AS MATERIALIZED (SELECT id,title FROM grid_source.geopath_demo_category),
billboard_tab_data AS MATERIALIZED (SELECT billboardId,demoId,frequency,geoIndex,geopathRange,geopathRatingsBy,id,reach,reachPer,rowStatus,total,trpPer FROM grid_source.billboard_tab_data WHERE billboardId IN (SELECT billboardId FROM availability)),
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
                COALESCE(at.content, a.advertisingTypeDesc, '') AS "Media Type",
                COALESCE(atp.content, '') AS "Media Type Parent",
                CASE WHEN at.isDigital = 1 THEN 'Digital' ELSE 'Static' END AS "Static/Digital",
                TRIM(grid_source.concat((TRIM(TRAILING '.' FROM TRIM(TRAILING '0' FROM (ROUND(COALESCE(b.height, 0) / 12, 2))::text)))::text,(CASE WHEN COALESCE(b.height, 0) > 0 OR COALESCE(b.width, 0) > 0 THEN ' x ' ELSE '' END)::text,(TRIM(TRAILING '.' FROM TRIM(TRAILING '0' FROM (ROUND(COALESCE(b.width, 0) / 12, 2))::text)))::text)) AS "Dimensions",
                ROUND(COALESCE(b.height, 0) / 12, 2) AS "Height",
                ROUND(COALESCE(b.width, 0) / 12, 2) AS "Width",
                b.adHeight AS "Pixel Height",
                b.adWidth AS "Pixel Width",
                CASE WHEN COALESCE(b.adWidth, 0) > 0 AND COALESCE(b.adHeight, 0) > 0 THEN grid_source.concat((b.adWidth)::text,('x')::text,(b.adHeight)::text) ELSE '' END AS "Resolution",
                COALESCE(primary_demo.total, b.tab18Plus, b.dailyEffectiveCirculation * 7, 0) AS "Impressions",
                b.dailyEffectiveCirculation AS "DEC",
                b.tab18Plus AS "TAB/Geopath Impressions",
                b.tab18Plus AS "Geopath 18+ Weekly Impressions",
                CASE WHEN COALESCE(b.tab18Plus, 0) > 0 THEN b.tab18Plus * 4 ELSE NULL END AS "Geopath 18+ 4-Week Impressions",
                selected_demo.demoTitle AS "Selected Geopath Demo",
                primary_demo.total AS "Selected Demo Impressions",
                primary_demo.reach AS "Selected Demo Reach",
                primary_demo.reachPer AS "Selected Demo Reach Percent",
                primary_demo.frequency AS "Selected Demo Frequency",
                primary_demo.trpPer AS "Selected Demo TRP",
                primary_demo.geoIndex AS "Selected Demo Index",
                CASE WHEN COALESCE(grid_source.nonblank(b.tabId), '') = '' THEN b.dailyEffectiveCirculation * 7 ELSE NULL END AS "Weekly Non-Geopath Impressions",
                CASE WHEN COALESCE(grid_source.nonblank(b.tabId), '') = '' THEN b.dailyEffectiveCirculation * 28 ELSE NULL END AS "4-Week Non-Geopath Impressions",
                CASE WHEN COALESCE(b.tab18Plus, 0) > 0 THEN 'Geopath' WHEN COALESCE(b.dailyEffectiveCirculation, 0) > 0 THEN 'DEC' ELSE '' END AS "Impressions Source",
                b.tabId AS "Geopath ID",
                b.tabOOHR AS "Geopath OOHR",
                b.tab18_34 AS "TAB 18-34",
                b.tab18_49 AS "TAB 18-49",
                b.tab25_49 AS "TAB 25-49",
                a.askingPrice AS "Rate",
                ROUND(COALESCE(NULLIF(a.marketRate, 0), b.vendorFourWeek, b.fourWeekRate, 0) * COALESCE(NULLIF(p.crPercent, 0), 135) / 100, 2) AS "Client Rate",
                COALESCE(NULLIF(a.marketRate, 0), b.vendorFourWeek, b.fourWeekRate) AS "Rate Card",
                COALESCE(NULLIF(p.crPercent, 0), 135) AS "Client Rate Card %",
                ROUND(ROUND(COALESCE(NULLIF(a.marketRate, 0), b.vendorFourWeek, b.fourWeekRate, 0) * COALESCE(NULLIF(p.crPercent, 0), 135) / 100, 2) * COALESCE(NULLIF(p.crPercent, 0), 135) / 100, 2) AS "Client Rate Card",
                COALESCE(NULLIF(a.marketRate, 0), b.fourWeekRate) AS "Four Week Rate",
                b.doaFourWeek AS "DOA Four Week Rate",
                b.vendorFourWeek AS "Vendor Four Week Rate",
                a.productionCost AS "Production Cost",
                a.installationCost AS "Install Cost",
                '' AS "Client Production Cost",
                '' AS "Client Install Cost",
                CASE WHEN b.isIlluminated = 1 OR b.ill > 0 THEN 'Yes' WHEN b.isIlluminated = 2 THEN 'No' ELSE '' END AS "Illumination",
                b.ill AS "Illumination Value",
                b.adLength AS "Spot Length",
                b.loopLength AS "Loop Length",
                CASE WHEN b.adLength > 0 OR b.loopLength > 0 THEN grid_source.concat((b.adLength)::text,(' / ')::text,(b.loopLength)::text) ELSE '' END AS "Ad Length / Loop Length",
                CASE WHEN at.isDigital = 1 THEN
                    grid_source.concat((':')::text,((CASE WHEN COALESCE(b.adLength, 0) > 0 THEN CAST(FLOOR(b.adLength) AS bigint) ELSE 8 END))::text,('/')::text,((CASE WHEN COALESCE(b.loopLength, 0) > 0 AND COALESCE(b.adLength, 0) > 0 THEN CAST(FLOOR(b.loopLength / b.adLength) AS bigint) ELSE (CASE WHEN COALESCE(b.maxAdvertisers, 0) > 0 THEN CAST(b.maxAdvertisers AS bigint) ELSE (CASE WHEN COALESCE(a.spots, 0) > 0 THEN CAST(a.spots AS bigint) ELSE 1 END) END) END))::text,('/:')::text,((CASE WHEN COALESCE(b.loopLength, 0) > 0 THEN CAST(FLOOR(b.loopLength) AS bigint) ELSE 64 END))::text)
                    ELSE '' END AS "Spot/Spots/Loop",
                a.spots AS "Spots",
                CASE WHEN b.loopLength > 0 THEN ROUND(86400 / b.loopLength, 0) ELSE NULL END AS "Spots Per Day",
                b.maxAdvertisers AS "Max Advertisers",
                CASE WHEN at.isDigital = 1 AND COALESCE(b.maxAdvertisers, 0) > 0 THEN ROUND((CASE WHEN COALESCE(a.spots, 0) > 0 THEN a.spots ELSE 1 END / b.maxAdvertisers), 4) ELSE NULL END AS "SOV",
                CASE WHEN at.isDigital = 1 AND COALESCE(b.maxAdvertisers, 0) > 0 THEN ROUND((CASE WHEN COALESCE(a.spots, 0) > 0 THEN a.spots ELSE 1 END / b.maxAdvertisers), 4) ELSE NULL END AS "Share Of Voice",
                CASE WHEN at.isDigital = 1 THEN CASE WHEN b.motion = 1 THEN 'Full Motion' WHEN b.motion = 2 THEN 'Static' ELSE '' END ELSE '' END AS "Static or Full Motion",
                CASE WHEN COALESCE(b.quantity, 0) > 0 THEN b.quantity ELSE 1 END AS "Quantity",
                1 AS "Face Count",
                b.description AS "Description",
                b.restrictions AS "Restrictions",
                CASE WHEN TRIM(LOWER(COALESCE(b.restrictions, ''))) = 'no restrictions' OR COALESCE(grid_source.nonblank(b.restrictions), '') = '' THEN 'N' ELSE 'Y' END AS "Has Restrictions",
                b.cancellationPolicy AS "Cancellation Policy",
                COALESCE(grid_source.nonblank(a.notes), b.comments) AS "Comments",
                CASE WHEN COALESCE(b.tab18Plus, 0) > 0 THEN ROUND((COALESCE(NULLIF(a.marketRate, 0), b.vendorFourWeek, b.fourWeekRate, 0) / b.tab18Plus) * 1000, 2) ELSE NULL END AS "CPM",
                CASE WHEN a.available = 1 THEN 'Available' WHEN a.available = 2 THEN 'Unavailable' ELSE '' END AS "Status",
                CASE
                    WHEN COALESCE(grid_source.nonblank(specDoc.document), '') <> '' THEN grid_source.concat(('https://doamanager.com/')::text,(specDoc.document)::text)
                    ELSE grid_source.concat(('https://doamanager.com/generateSpecSheets.php?billboardId=')::text,(b.id)::text)
                END AS "Spec Sheet URL",
                CASE WHEN COALESCE(grid_source.nonblank(oneSheet.document), '') <> '' THEN grid_source.concat(('https://doamanager.com/')::text,(oneSheet.document)::text) ELSE '' END AS "Sales Sheet URL",
                CASE WHEN COALESCE(grid_source.nonblank(oneSheet.document), '') <> '' THEN grid_source.concat(('https://doamanager.com/')::text,(oneSheet.document)::text) ELSE '' END AS "Rate Card File URL",
                CASE
                    WHEN COALESCE(grid_source.nonblank(img.document), '') <> '' THEN grid_source.concat(('https://doamanager.com/')::text,(img.document)::text)
                    WHEN COALESCE(grid_source.nonblank(b.externalImageURL), '') <> '' THEN b.externalImageURL
                    ELSE ''
                END AS "Image URL",
                COALESCE(a.vendorNotes, a.notes, '') AS "Notes",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.startDate), p.startDate), '%c/%e/%Y') AS "Flight Start",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.endDate), p.endDate), '%c/%e/%Y') AS "Flight End",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.startDate), p.startDate), '%c/%e/%Y') AS "Vendor Start Date",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.endDate), p.endDate), '%c/%e/%Y') AS "Vendor End Date",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.startDate), p.startDate), '%Y-%m-%d') AS "Vendor Start Date ISO",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.endDate), p.endDate), '%Y-%m-%d') AS "Vendor End Date ISO",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.startDate), p.startDate), '%b %e, %Y') AS "Vendor Start Date Abbrev Month",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.endDate), p.endDate), '%b %e, %Y') AS "Vendor End Date Abbrev Month",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.startDate), p.startDate), '%M %e, %Y') AS "Vendor Start Date Full Month",
                grid_source.date_format(COALESCE(grid_source.valid_date(a.endDate), p.endDate), '%M %e, %Y') AS "Vendor End Date Full Month",
                grid_source.date_format(grid_source.valid_date(a.startDate), '%c/%e/%Y') AS "Availability Start Date",
                grid_source.date_format(grid_source.valid_date(a.endDate), '%c/%e/%Y') AS "Availability End Date",
                grid_source.date_format(p.startDate, '%c/%e/%Y') AS "Proposal Start Date",
                grid_source.date_format(p.endDate, '%c/%e/%Y') AS "Proposal End Date",
                grid_source.concat((grid_source.date_format(COALESCE(grid_source.valid_date(a.startDate), p.startDate), '%c/%e/%Y'))::text,(' - ')::text,(grid_source.date_format(COALESCE(grid_source.valid_date(a.endDate), p.endDate), '%c/%e/%Y'))::text) AS "Flight Dates",
                p.periods AS "Periods",
                '4-week' AS "Cycle Type",
                CASE WHEN COALESCE(b.tab18Plus, 0) > 0 THEN ROUND(b.tab18Plus * COALESCE(p.periods, 1) * 4, 0) ELSE NULL END AS "Geopath Total 18+ Impressions",
                CASE WHEN COALESCE(b.dailyEffectiveCirculation, 0) > 0 THEN ROUND(b.dailyEffectiveCirculation * COALESCE(p.periods, 1) * 28, 0) ELSE NULL END AS "Non-Audited Total Impressions",
                CASE WHEN COALESCE(b.tab18Plus, 0) > 0 THEN b.tab18Plus * 4 WHEN COALESCE(b.dailyEffectiveCirculation, 0) > 0 THEN b.dailyEffectiveCirculation * 28 ELSE NULL END AS "Impressions Per Cycle",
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
                '' AS "Closest Location",
                '' AS "Closest Location and Distance",
                '' AS "Closest Location #",
                '' AS "Closest Location with Address",
                '' AS "Closest Location Full",
                '' AS "Distance to Closest Location",
                '' AS "Locations In Range",
                grid_source.concat((b.latitude)::text,(' / ')::text,(b.longitude)::text) AS "Latitude / Longitude"
             FROM availability a
             JOIN proposal p ON p.id = a.proposalId
             JOIN billboard b ON b.id = a.billboardId AND b.rowStatus = 1
             LEFT JOIN company c ON c.id = b.companyId
             LEFT JOIN lu_market m ON m.id = b.marketId
             LEFT JOIN plu_states s ON s.id = b.state
             LEFT JOIN lu_direction dir ON dir.id = b.direction
             LEFT JOIN lu_billboardread br ON br.id = b.bbRead
             LEFT JOIN lu_advertisingtype at ON at.id = b.typeId
             LEFT JOIN lu_advertisingtypeparent atp ON atp.id = at.parentId
             LEFT JOIN document img ON img.id = b.imageId AND img.rowStatus = 1
             LEFT JOIN document oneSheet ON oneSheet.id = b.oneSheetId AND oneSheet.rowStatus = 1
             LEFT JOIN document specDoc ON specDoc.id = b.customSpecsheetId AND specDoc.rowStatus = 1
             LEFT JOIN location shipLoc ON shipLoc.id = b.shipToLocationId AND shipLoc.rowStatus = 1
             LEFT JOIN plu_states shipState ON shipState.id = shipLoc.state
             LEFT JOIN (
                SELECT pt.proposalId, pt.demoId, d.title AS demoTitle
                  FROM proposal_tab pt
                  LEFT JOIN geopath_demo_category d ON d.id = pt.demoId
                 WHERE pt.proposalId=$1
                   AND pt.demoId IS NOT NULL
                 ORDER BY pt.id ASC
                 LIMIT 1
             ) selected_demo ON selected_demo.proposalId = a.proposalId
             LEFT JOIN primary_demo_latest primary_demo ON primary_demo.billboardId=b.id
             WHERE a.proposalId = $1
               AND a.rowStatus = 1
             ORDER BY m.dmaShort ASC, at.isDigital ASC, at.content ASC, b.unitNumber ASC, a.id ASC
