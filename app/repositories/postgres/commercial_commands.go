package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"gohst/app/commercial"
	"gohst/app/contracts"
	"gohst/app/models"
	"gohst/app/services"
	"slices"
	"strings"
	"time"
)

func (r *Commercials) Command(ctx context.Context, a models.StaffProfile, id int64, original commercial.Command) (commercial.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	out := commercial.Response{}
	tx, e := beginTrackedTx(ctx, r.db, nil, a, "commercial."+original.Action)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `SET LOCAL jit=off;SET LOCAL lock_timeout='5s'`); e != nil {
		return out, e
	}
	// The receipt key is actor-wide, including commands for different proposals.
	// Serialize that key before taking the campaign lock so concurrent reuse is a
	// readable conflict rather than a unique-constraint failure after writes.
	if !original.Preview {
		if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('commercial-receipt:'||$1::text||':'||$2,0))`, a.ID, original.RequestKey); e != nil {
			return out, e
		}
	}
	// Match the campaign/flight lock first, then the existing RFP deadline lock.
	if _, e = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(617230421,$1::integer),pg_advisory_xact_lock($1::bigint+711170300000)`, id); e != nil {
		return out, e
	}
	w, e := commercialState(ctx, tx, a, id, 1)
	if e != nil {
		return out, e
	}
	hash := mediaHash(original)
	if !original.Preview {
		var previousHash string
		var receiptCampaign int64
		var result []byte
		e = tx.QueryRowContext(ctx, `SELECT campaign_id,digest,result FROM campaign.command_receipts WHERE actor_id=$1 AND request_key=$2`, a.ID, original.RequestKey).Scan(&receiptCampaign, &previousHash, &result)
		if e == nil {
			if receiptCampaign != id || previousHash != hash {
				return out, services.ErrConflict
			}
			var v commercial.Result
			if e = json.Unmarshal(result, &v); e != nil {
				return out, e
			}
			out.Result = &v
			return out, tx.Commit()
		}
		if e != sql.ErrNoRows {
			return out, e
		}
	}
	if original.Proof != w.Proof || original.Revision != w.Revision {
		return out, services.ErrConflict
	}
	if w.Campaign.RowStatus != 1 && original.Action != "restore" && original.Action != "version" {
		return out, services.ErrDeleted
	}
	if w.Campaign.RowStatus == 1 && original.Action == "restore" {
		return out, commercialError("This proposal is already current.")
	}
	c := original
	c.Fields = map[string]string{}
	for k, v := range original.Fields {
		f, ok := commercial.Definition(k)
		_ = f
		if !ok {
			c.Fields[k] = v
			continue
		}
		if commercial.Comparable(k, v) != w.Fields[k] || original.Action == "duplicate" {
			c.Fields[k] = v
		}
	}
	c, e = commercial.Normalize(c)
	if e != nil {
		return out, e
	}
	before := w.Fields
	base := before
	if c.Action == "duplicate" {
		base = commercial.DuplicateDefaults(before)
	}
	after := map[string]string{}
	for k, v := range base {
		after[k] = v
	}
	impact := commercial.Impact{Changes: []commercial.Change{}, Warnings: []string{}}
	if slices.Contains([]string{"edit", "stage", "duplicate"}, c.Action) {
		after, impact.Changes, e = commercial.Merged(base, c)
		if e != nil {
			return out, e
		}
		if e = validateCommercialReferences(ctx, tx, w, after, c); e != nil {
			return out, e
		}
	}
	graph, e := loadCommercialGraph(ctx, tx, id, c.Action == "duplicate")
	if e != nil {
		return out, e
	}
	impact.Counts = graphCounts(graph)
	if e = tx.QueryRowContext(ctx, `SELECT (SELECT count(*)FROM contracts.records WHERE campaign_id=$1 AND kind IN('vendor','agency')AND((legacy_id IS NOT NULL AND(coalesce(data->>'miInitials','')<>''OR coalesce(data->>'vendorInitials','')<>''))OR EXISTS(SELECT 1 FROM contracts.events ev WHERE ev.kind=contracts.records.kind AND ev.record_id=contracts.records.id AND ev.action='issue'))),(SELECT count(*)FROM financial.issuance_documents WHERE campaign_id=$1),(SELECT count(*)FROM rfp.requests WHERE campaign_id=$1 AND native AND state<>'cancelled')`, id).Scan(&impact.IssuedContracts, &impact.AccountingDocuments, &impact.PublishedRequests); e != nil {
		return out, e
	}
	if impact.IssuedContracts+impact.AccountingDocuments > 0 {
		impact.Warnings = append(impact.Warnings, "Existing contracts and accounting documents remain immutable. Review changes against those agreements before issuing new documents.")
	}
	if c.NewProduct != nil {
		impact.Changes = append(impact.Changes, commercial.Change{Key: "new_product", Label: "New product", Before: w.Labels["productId"], After: c.NewProduct.Name + " (" + c.NewProduct.Code + ")"})
	}
	if c.NewBuyer != nil {
		impact.Changes = append(impact.Changes, commercial.Change{Key: "new_buyer", Label: "New media buyer", Before: w.Labels["contactId"], After: c.NewBuyer.First + " " + c.NewBuyer.Last})
	}
	if impact.PublishedRequests > 0 {
		impact.Warnings = append(impact.Warnings, "Published RFP envelopes are preserved. Notify vendors explicitly when current proposal requirements change.")
	}
	clientChanged := after["clientId"] != before["clientId"]
	if clientChanged || c.Action == "duplicate" && c.Copy.Locations {
		usable := scopedLocations(graph, commercial.ID(after["clientId"]))
		impact.DetachedLists = int64(len(graph.Locations) - len(usable))
		if impact.DetachedLists > 0 && !c.DetachClientLists {
			return out, &commercial.Invalid{Fields: map[string]string{"detach_client_lists": "Some linked location libraries are missing, archived or belong to another client. Explicitly detach/omit those links before continuing."}}
		}
		if impact.DetachedLists > 0 {
			impact.Warnings = append(impact.Warnings, "Incompatible client libraries will be detached/omitted. Their locations and source associations are retained in history.")
		}
	}
	flights := []commercialFlightChange{}
	if c.Action == "edit" && after["billingTypeId"] != before["billingTypeId"] {
		flights, e = commercialPeriods(ctx, tx, id, int(commercial.ID(after["billingTypeId"])), c.PeriodPolicy)
		if e != nil {
			return out, e
		}
		impact.RecalculatedFlights = int64(len(flights))
		if c.PeriodPolicy == "preserve" {
			impact.Warnings = append(impact.Warnings, "Custom flight periods are preserved while future billing uses the new billing type.")
		} else {
			impact.Warnings = append(impact.Warnings, "Current flight periods will be recalculated from their actual dates. Issued schedules remain frozen.")
		}
	}
	if (c.Action == "stage" && (before["status"] == "2" && after["status"] != "2" || after["jobStatus"] == "3") || c.Action == "archive") && impact.IssuedContracts+impact.AccountingDocuments > 0 && !c.AcknowledgeIssued {
		return out, &commercial.Invalid{Fields: map[string]string{"acknowledge_issued": "Acknowledge the existing issued or accounting evidence before changing this lifecycle state."}}
	}
	if c.Action == "duplicate" {
		if c.Copy.Locations {
			impact.Counts.Locations -= impact.DetachedLists
		}
		if e = duplicateImpact(ctx, tx, graph, c, &impact); e != nil {
			return out, e
		}
		impact.Warnings = append(impact.Warnings, "The copy starts Open at version 1. Contracts, invoices/payments, holds, provider deliveries, RFP answers, execution flights and generated files are not copied.")
		if c.Copy.Prices && c.Copy.Media {
			impact.Warnings = append(impact.Warnings, "Copied line prices are planning values and require fresh availability/quote review.")
		}
	}
	// References are resolved again for readable review and included in the token;
	// a renamed/revoked catalog selection cannot silently change the reviewed result.
	preview := w
	preview.Fields = after
	preview.Labels = map[string]string{}
	preview.Options = map[string][]commercial.Option{}
	if e = commercialOptions(ctx, tx, &preview); e != nil {
		return out, e
	}
	for i, ch := range impact.Changes {
		if f, ok := commercial.Definition(ch.Key); ok && (f.Kind == "reference") {
			if label := w.Labels[ch.Key]; label != "" {
				impact.Changes[i].Before = label + " (#" + ch.Before + ")"
			}
			if label := preview.Labels[ch.Key]; label != "" {
				impact.Changes[i].After = label + " (#" + ch.After + ")"
			}
		}
	}
	impact.Fingerprint = mediaHash([]any{json.RawMessage(graph.Raw), graph.Layout, flights, preview.Labels, preview.Options, impact})
	token := ""
	// Review transport flags and its returned token are not part of the command's
	// semantic digest; use one deterministic candidate for preview and apply.
	reviewCommand := c
	reviewCommand.Preview = false
	reviewCommand.PreviewToken = ""
	token = mediaHash([]any{w.Proof, reviewCommand, impact.Fingerprint})
	if original.Preview {
		preview.PreviewToken = token
		preview.Impact = impact
		if c.Markets != nil {
			preview.Markets = *c.Markets
		}
		if c.Audiences != nil {
			preview.Audiences = *c.Audiences
		}
		out.Workspace = &preview
		return out, tx.Commit()
	}
	if original.PreviewToken == "" || original.PreviewToken != token {
		return out, commercialError("Proposal inputs or related records changed. Preview this action again before saving.")
	}
	if _, e = tx.ExecContext(ctx, `SELECT set_config('campaign.version_batch','1',true),set_config('campaign.change_reason',$1,true)`, c.Reason); e != nil {
		return out, e
	}
	result := commercial.Result{CampaignID: id, Version: w.Campaign.Version, Revision: w.Revision, Message: "No changes were needed."}
	changed := len(impact.Changes) > 0 || c.NewBuyer != nil || c.NewProduct != nil || c.Markets != nil && !slices.Equal(*c.Markets, w.Markets) || c.Audiences != nil && mediaHash(*c.Audiences) != mediaHash(w.Audiences)
	if c.Action == "duplicate" {
		result, e = duplicateCommercial(ctx, tx, a, w, after, graph, c)
		if e != nil {
			return out, e
		}
	} else if changed || c.Action != "edit" && c.Action != "stage" {
		if e = applyCommercial(ctx, tx, a, w, after, c, flights, graph); e != nil {
			return out, e
		}
		if e = tx.QueryRowContext(ctx, `SELECT campaign.mark_changed($1,$2,true)`, id, c.Reason).Scan(&result.Version); e != nil {
			return out, e
		}
		result.Changed = true
		result.Message = "Proposal updated and an immutable version captured."
		if e = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT revision FROM campaign.records WHERE campaign_id=$1),0)`, id).Scan(&result.Revision); e != nil {
			return out, e
		}
	}
	raw, e := json.Marshal(result)
	if e != nil {
		return out, e
	}
	if _, e = tx.ExecContext(ctx, `INSERT INTO campaign.command_receipts(actor_id,campaign_id,request_key,digest,result)VALUES($1,$2,$3,$4,$5)`, a.ID, id, original.RequestKey, hash, string(raw)); e != nil {
		return out, e
	}
	if result.Changed {
		eventType := "proposal_updated"
		if c.Action == "duplicate" {
			eventType = "proposal_created"
		}
		if c.Action == "stage" && before["status"] != "2" && after["status"] == "2" {
			eventType = "proposal_won"
		}
		if _, e = PublishActivity(ctx, tx, models.ActivityDraft{OperationKey: "proposal:" + formatInt(id) + ":" + original.RequestKey, EventType: eventType, Category: "sales", SubjectType: "proposal", SubjectID: result.CampaignID, CampaignID: result.CampaignID, ActorID: a.ID, Title: map[string]string{"edit": "Proposal commercial details updated", "stage": "Proposal lifecycle updated", "duplicate": "Proposal duplicated", "version": "Proposal version captured", "archive": "Proposal archived", "restore": "Proposal restored"}[c.Action], Summary: after["campaignName"], RelatedLegacyUsers: []int64{commercial.ID(after["userId"]), commercial.ID(after["csrId"])}, Metadata: map[string]any{"proposalTitle": after["campaignName"], "sourceProposalId": id, "version": result.Version}}); e != nil {
			return out, e
		}
	}
	out.Result = &result
	return out, tx.Commit()
}
func proposalMilestones(before, after map[string]string) {
	date := contracts.BusinessDate(time.Now())
	if after["status"] == "1" && (before["dateToOpen"] == "" || strings.HasPrefix(before["dateToOpen"], "0000-")) {
		after["dateToOpen"] = date
	}
	if after["status"] == "2" && (before["dateToContract"] == "" || strings.HasPrefix(before["dateToContract"], "0000-")) {
		loc, _ := time.LoadLocation("America/New_York")
		after["dateToContract"] = time.Now().In(loc).Format("2006-01-02 15:04:05")
	}
}
