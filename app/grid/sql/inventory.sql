WITH billboard AS MATERIALIZED (SELECT adHeight,adLength,adWidth,address,bbRead,billboardImage,cancellationPolicy,city,comments,companyId,county,dailyEffectiveCirculation,description,direction,doaFourWeek,externalImageURL,fourWeekRate,height,id,ill,imageId,installationCost,isIlluminated,iuid,latitude,locationName,longitude,loopLength,marketId,maxAdvertisers,productionCost,restrictions,rowStatus,specSheetURL,state,status,tab18Plus,tab18_34,tab18_49,tab25_49,tabId,tabOOHR,typeId,unitNumber,vendorFourWeek,width,zip FROM grid_source.billboard WHERE rowStatus=1 AND status=1 AND companyId>0 AND companyId NOT IN (2399,2400,2401,1341,2460,9159,9067,2466,2461,1342,2467,2465,8643,6407)),
company AS MATERIALIZED (SELECT companyName,id FROM grid_source.company),
lu_market AS MATERIALIZED (SELECT dma,dmaShort,id,rank FROM grid_source.lu_market),
plu_states AS MATERIALIZED (SELECT abbreviation,id,state FROM grid_source.plu_states),
lu_direction AS MATERIALIZED (SELECT abbreviation,content,id FROM grid_source.lu_direction),
lu_billboardread AS MATERIALIZED (SELECT content,id FROM grid_source.lu_billboardread),
lu_advertisingtype AS MATERIALIZED (SELECT content,id,isDigital,parentId FROM grid_source.lu_advertisingtype),
lu_advertisingtypeparent AS MATERIALIZED (SELECT content,id FROM grid_source.lu_advertisingtypeparent),
document AS MATERIALIZED (SELECT document,gType,id,rowStatus FROM grid_source.document WHERE id IN (SELECT imageId FROM billboard))
SELECT
                b.id AS "Billboard ID",
                b.iuid AS "IUID",
                b.unitNumber AS "Unit Number",
                grid_source.concat((COALESCE(grid_source.nonblank(c.companyName), grid_source.concat(('Vendor ')::text,(b.companyId)::text)))::text,(' - ')::text,(COALESCE(grid_source.nonblank(b.unitNumber), grid_source.concat(('ID ')::text,(b.id)::text)))::text) AS "External Unique Unit ID",
                grid_source.concat((b.companyId)::text,('-')::text,(COALESCE(grid_source.nonblank(b.unitNumber), b.id::text))::text) AS "Vendor Unit Key",
                COALESCE(dup.unit_count, 0) AS "Unit Number Collision Count",
                CASE WHEN COALESCE(dup.unit_count, 0) > 1 THEN 'Collision risk: use External Unique Unit ID or Vendor Unit Key for agency imports' ELSE '' END AS "Unit Number Collision Warning",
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
                CASE WHEN b.latitude IS NULL OR b.latitude = 0 THEN NULL ELSE b.latitude END AS "Latitude",
                CASE WHEN b.longitude IS NULL OR b.longitude = 0 THEN NULL ELSE b.longitude END AS "Longitude",
                COALESCE(dir.content, '') AS "Direction Facing",
                COALESCE(dir.abbreviation, '') AS "Facing",
                COALESCE(br.content, '') AS "Read",
                COALESCE(at.content, '') AS "Media Type",
                COALESCE(atp.content, '') AS "Media Type Parent",
                CASE WHEN at.isDigital = 1 THEN 'Digital' ELSE 'Static' END AS "Static/Digital",
                TRIM(grid_source.concat((TRIM(TRAILING '.' FROM TRIM(TRAILING '0' FROM (ROUND(COALESCE(b.height, 0) / 12, 2))::text)))::text,(CASE WHEN COALESCE(b.height, 0) > 0 OR COALESCE(b.width, 0) > 0 THEN ' x ' ELSE '' END)::text,(TRIM(TRAILING '.' FROM TRIM(TRAILING '0' FROM (ROUND(COALESCE(b.width, 0) / 12, 2))::text)))::text)) AS "Dimensions",
                CASE WHEN COALESCE(b.height, 0) > 0 THEN ROUND(b.height / 12, 2) ELSE NULL END AS "Height",
                CASE WHEN COALESCE(b.width, 0) > 0 THEN ROUND(b.width / 12, 2) ELSE NULL END AS "Width",
                CASE WHEN COALESCE(b.height, 0) > 0 OR COALESCE(b.width, 0) > 0 THEN 'Feet' ELSE '' END AS "Width/Height Unit",
                CASE WHEN COALESCE(b.adHeight, 0) > 0 THEN b.adHeight ELSE NULL END AS "Pixel Height",
                CASE WHEN COALESCE(b.adWidth, 0) > 0 THEN b.adWidth ELSE NULL END AS "Pixel Width",
                CASE WHEN COALESCE(b.adWidth, 0) > 0 AND COALESCE(b.adHeight, 0) > 0 THEN grid_source.concat((b.adWidth)::text,('x')::text,(b.adHeight)::text) ELSE '' END AS "Resolution",
                CASE WHEN COALESCE(b.adWidth, 0) > 0 OR COALESCE(b.adHeight, 0) > 0 THEN 'Pixels' ELSE '' END AS "File Dimensions Unit",
                CASE WHEN COALESCE(b.tab18Plus, b.dailyEffectiveCirculation, 0) > 0 THEN COALESCE(b.tab18Plus, b.dailyEffectiveCirculation) ELSE NULL END AS "Impressions",
                CASE WHEN COALESCE(b.dailyEffectiveCirculation, 0) > 0 THEN b.dailyEffectiveCirculation ELSE NULL END AS "DEC",
                CASE WHEN COALESCE(b.tab18Plus, 0) > 0 THEN b.tab18Plus ELSE NULL END AS "TAB/Geopath Impressions",
                CASE WHEN COALESCE(grid_source.nonblank(b.tabId), '') = '' AND COALESCE(b.dailyEffectiveCirculation, 0) > 0 THEN b.dailyEffectiveCirculation * 7 ELSE NULL END AS "Weekly Non-Geopath Impressions",
                b.tabId AS "Geopath ID",
                CASE WHEN COALESCE(b.tabOOHR, 0) > 0 THEN b.tabOOHR ELSE NULL END AS "Geopath OOHR",
                CASE WHEN COALESCE(b.tab18_34, 0) > 0 THEN b.tab18_34 ELSE NULL END AS "TAB 18-34",
                CASE WHEN COALESCE(b.tab18_49, 0) > 0 THEN b.tab18_49 ELSE NULL END AS "TAB 18-49",
                CASE WHEN COALESCE(b.tab25_49, 0) > 0 THEN b.tab25_49 ELSE NULL END AS "TAB 25-49",
                CASE WHEN COALESCE(b.fourWeekRate, 0) > 0 THEN b.fourWeekRate ELSE NULL END AS "Rate",
                CASE WHEN COALESCE(b.fourWeekRate, 0) > 0 THEN b.fourWeekRate ELSE NULL END AS "Four Week Rate",
                CASE WHEN COALESCE(b.doaFourWeek, 0) > 0 THEN b.doaFourWeek ELSE NULL END AS "DOA Four Week Rate",
                CASE WHEN COALESCE(b.vendorFourWeek, 0) > 0 THEN b.vendorFourWeek ELSE NULL END AS "Vendor Four Week Rate",
                CASE WHEN COALESCE(b.productionCost, 0) > 0 THEN b.productionCost ELSE NULL END AS "Production Cost",
                CASE WHEN COALESCE(b.installationCost, 0) > 0 THEN b.installationCost ELSE NULL END AS "Install Cost",
                CASE WHEN b.isIlluminated = 1 OR b.ill > 0 THEN 'Yes' WHEN b.isIlluminated = 2 THEN 'No' ELSE '' END AS "Illumination",
                CASE WHEN COALESCE(b.ill, 0) > 0 THEN b.ill ELSE NULL END AS "Illumination Value",
                CASE WHEN COALESCE(b.adLength, 0) > 0 THEN b.adLength ELSE NULL END AS "Spot Length",
                CASE WHEN COALESCE(b.loopLength, 0) > 0 THEN b.loopLength ELSE NULL END AS "Loop Length",
                CASE WHEN COALESCE(b.maxAdvertisers, 0) > 0 THEN b.maxAdvertisers ELSE NULL END AS "Max Advertisers",
                1 AS "Face Count",
                b.description AS "Description",
                b.restrictions AS "Restrictions",
                CASE WHEN TRIM(LOWER(COALESCE(b.restrictions, ''))) = 'no restrictions' OR COALESCE(grid_source.nonblank(b.restrictions), '') = '' THEN 'N' ELSE 'Y' END AS "Has Restrictions",
                b.cancellationPolicy AS "Cancellation Policy",
                b.comments AS "Comments",
                CASE WHEN COALESCE(b.tab18Plus, 0) > 0 THEN ROUND((COALESCE(b.vendorFourWeek, b.fourWeekRate, 0) / b.tab18Plus) * 1000, 2) ELSE NULL END AS "CPM",
                CASE WHEN b.status = 1 THEN 'Active' WHEN b.status = 2 THEN 'Inactive' ELSE '' END AS "Status",
                COALESCE(grid_source.nonblank(b.specSheetURL), grid_source.concat(('https://doamanager.com/generateSpecSheets.php?billboardId=')::text,(b.id)::text)) AS "Spec Sheet URL",
                '' AS "Image URL",
                img.document AS "__Image Document",
                img.gType AS "__Image GType",
                b.billboardImage AS "__Billboard Image",
                b.externalImageURL AS "__External Image URL",
                '' AS "Notes"
             FROM billboard b
             LEFT JOIN company c ON c.id = b.companyId
             LEFT JOIN lu_market m ON m.id = b.marketId
             LEFT JOIN plu_states s ON s.id = b.state
             LEFT JOIN lu_direction dir ON dir.id = b.direction
             LEFT JOIN lu_billboardread br ON br.id = b.bbRead
             LEFT JOIN lu_advertisingtype at ON at.id = b.typeId
             LEFT JOIN lu_advertisingtypeparent atp ON atp.id = at.parentId
             LEFT JOIN document img ON img.id = b.imageId AND img.rowStatus = 1
             LEFT JOIN (
                SELECT dup_b.unitNumber, COUNT(*) AS unit_count, COUNT(DISTINCT dup_b.companyId) AS vendor_count
                  FROM billboard dup_b
                  LEFT JOIN company dup_c ON dup_c.id = dup_b.companyId
                 WHERE dup_b.rowStatus = 1
                   AND dup_b.status = 1
                   AND COALESCE(grid_source.nonblank(dup_b.unitNumber), '') <> ''
                    AND dup_b.companyId NOT IN (2399,2400,2401,1341,2460,9159,9067,2466,2461,1342,2467,2465,8643,6407) AND LOWER(COALESCE(dup_c.companyName, '')) NOT LIKE 'clear channel%' AND LOWER(COALESCE(dup_c.companyName, '')) NOT LIKE 'lamar%' AND LOWER(COALESCE(dup_c.companyName, '')) NOT LIKE 'outfront%'
                 GROUP BY dup_b.unitNumber
                HAVING COUNT(*) > 1 OR COUNT(DISTINCT dup_b.companyId) > 1
             ) dup ON dup.unitNumber = b.unitNumber
             WHERE b.rowStatus = 1
               AND b.status = 1
               AND b.companyId > 0
                AND b.companyId NOT IN (2399,2400,2401,1341,2460,9159,9067,2466,2461,1342,2467,2465,8643,6407) AND LOWER(COALESCE(c.companyName, '')) NOT LIKE 'clear channel%' AND LOWER(COALESCE(c.companyName, '')) NOT LIKE 'lamar%' AND LOWER(COALESCE(c.companyName, '')) NOT LIKE 'outfront%'
               
             ORDER BY
                CASE WHEN COALESCE(grid_source.nonblank(b.unitNumber), '') <> '' THEN 0 ELSE 1 END,
                CASE WHEN COALESCE(grid_source.nonblank(b.locationName), grid_source.nonblank(b.address), grid_source.nonblank(b.city), '') <> '' THEN 0 ELSE 1 END,
                b.unitNumber ASC,
                b.id ASC
             
