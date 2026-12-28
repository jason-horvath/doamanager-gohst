package services

import (
	"bytes"
	"context"
	"gohst/app/maildelivery"
	"gohst/app/models"
	"io"
	"strings"
)

type MailAttachmentsRepository interface {
	Page(context.Context, models.StaffProfile, int64, int64, maildelivery.AttachmentQuery) (maildelivery.AttachmentPage, error)
	Save(context.Context, models.StaffProfile, int64, int64, maildelivery.AttachmentCommand) (int64, error)
	Prepare(context.Context, models.StaffProfile, int64, []int64) ([]maildelivery.Notice, error)
}
type MailAttachmentsService struct {
	repo      MailAttachmentsRepository
	files     DocumentFiles
	documents *DocumentService
}

func NewMailAttachmentsService(r MailAttachmentsRepository, f DocumentFiles, d *DocumentService) *MailAttachmentsService {
	return &MailAttachmentsService{r, f, d}
}
func (s *MailAttachmentsService) Page(ctx context.Context, a models.StaffProfile, c, id int64, q maildelivery.AttachmentQuery) (maildelivery.AttachmentPage, error) {
	if !canBrowse(a) {
		return maildelivery.AttachmentPage{}, ErrForbidden
	}
	if c < 1 || id < 1 {
		return maildelivery.AttachmentPage{}, ErrNotFound
	}
	if q.Page == 0 {
		q.Page = 1
	}
	if q.HistoryPage == 0 {
		q.HistoryPage = 1
	}
	q.Query = strings.TrimSpace(q.Query)
	if q.Page < 1 || q.Page > 100000 || q.HistoryPage < 1 || q.HistoryPage > 100000 || !maildelivery.Text(q.Query, 160) {
		return maildelivery.AttachmentPage{}, ErrInvalidFilter
	}
	return s.repo.Page(ctx, a, c, id, q)
}
func (s *MailAttachmentsService) Save(ctx context.Context, a models.StaffProfile, c, id int64, cmd maildelivery.AttachmentCommand) (int64, error) {
	if !canBrowse(a) {
		return 0, ErrForbidden
	}
	if c < 1 || id < 1 {
		return 0, ErrNotFound
	}
	if !noteRequestKey.MatchString(cmd.RequestKey) || cmd.Revision < 0 || !maildelivery.Text(cmd.Reason, 1000) || strings.TrimSpace(cmd.Reason) == "" || !cmd.Acknowledged || len(cmd.Files) > maildelivery.MaxAttachments {
		return 0, rfpProblem("Select up to five exact file versions, provide a reason and acknowledge delivery to this vendor.")
	}
	seen := map[int64]bool{}
	for _, f := range cmd.Files {
		if f.FileID < 1 || f.LinkID < 1 || f.DocumentRevision < 1 || len(f.LinkProof) != 32 || seen[f.FileID] {
			return 0, rfpProblem("Choose each current file once, then reload if its version changed.")
		}
		seen[f.FileID] = true
	}
	return s.repo.Save(ctx, a, c, id, cmd)
}
func (s *MailAttachmentsService) Capture(ctx context.Context, a models.StaffProfile, c int64, ids []int64, cfg maildelivery.Config) (map[int64]maildelivery.Prepared, error) {
	notices, e := s.repo.Prepare(ctx, a, c, ids)
	if e != nil {
		return nil, e
	}
	prepared := map[int64]maildelivery.Prepared{}
	cache := map[int64][]byte{}
	bytesBudget := 0
	for _, n := range notices {
		if n.Message != nil || len(n.Attachments) == 0 {
			continue
		}
		for _, f := range n.Attachments {
			if !f.Valid {
				return nil, rfpProblem("A selected attachment changed or became unavailable. Review the selection before approval.")
			}
		}
		m, e := maildelivery.Render(n, cfg)
		if e != nil {
			return nil, e
		}
		files := []maildelivery.AttachmentBytes{}
		total := int64(0)
		for _, f := range n.Attachments {
			total += f.Size
			if total > maildelivery.MaxAttachmentBytes || f.Size < 1 {
				return nil, rfpProblem("Attachments must total at most 2 MiB per email.")
			}
			data, ok := cache[f.FileID]
			if !ok {
				reader, info, e := s.files.Open(ctx, f.StorageKey)
				if e != nil {
					return nil, rfpProblem("A selected attachment's bytes are missing. Recover the file before approval.")
				}
				data, e = io.ReadAll(io.LimitReader(reader, maildelivery.MaxAttachmentBytes+1))
				reader.Close()
				if e != nil {
					return nil, e
				}
				if info.Size != f.Size || int64(len(data)) != f.Size || maildelivery.Digest(data) != f.Digest {
					return nil, rfpProblem("A selected file's size or checksum differs from the catalog. Recover the file before approval.")
				}
				cache[f.FileID] = data
			}
			files = append(files, maildelivery.AttachmentBytes{File: f, Data: data})
		}
		m, e = maildelivery.Attach(m, files, cfg)
		if e != nil {
			return nil, e
		}
		bytesBudget += len(m.MIME)
		if bytesBudget > 8<<20 {
			return nil, rfpProblem("These captured messages exceed the 8 MiB approval limit. Select fewer recipients.")
		}
		prepared[n.ID] = maildelivery.Prepared{Proof: n.Proof, Message: m}
	}
	return prepared, nil
}
func (s *MailAttachmentsService) Upload(ctx context.Context, a models.StaffProfile, c, id int64, key, title string, ack bool, name string, r io.Reader) (models.CampaignDocument, error) {
	p, e := s.Page(ctx, a, c, id, maildelivery.AttachmentQuery{})
	if e != nil {
		return models.CampaignDocument{}, e
	}
	if p.Frozen {
		return models.CampaignDocument{}, rfpProblem("Retained email attachments are frozen. Publish a fresh notice to prepare different files.")
	}
	if !ack {
		return models.CampaignDocument{}, rfpProblem("Acknowledge that the upload will be stored in campaign documents and still requires selection/review.")
	}
	data, e := io.ReadAll(io.LimitReader(r, maildelivery.MaxAttachmentBytes+1))
	if e != nil {
		return models.CampaignDocument{}, e
	}
	if len(data) == 0 || len(data) > maildelivery.MaxAttachmentBytes {
		return models.CampaignDocument{}, rfpProblem("Upload a nonempty file no larger than 2 MiB for email attachment preparation.")
	}
	return s.documents.Change(ctx, a, c, 0, 0, "create", models.DocumentChange{RequestKey: key, Title: title}, name, bytes.NewReader(data))
}
func (s *MailDeliveryService) WithAttachments(a *MailAttachmentsService) *MailDeliveryService {
	s.attachments = a
	return s
}
func (s *MailDeliveryService) AttachmentPage(ctx context.Context, a models.StaffProfile, c, id int64, q maildelivery.AttachmentQuery) (maildelivery.AttachmentPage, error) {
	if s.attachments == nil {
		return maildelivery.AttachmentPage{}, ErrNotFound
	}
	return s.attachments.Page(ctx, a, c, id, q)
}
func (s *MailDeliveryService) SaveAttachments(ctx context.Context, a models.StaffProfile, c, id int64, cmd maildelivery.AttachmentCommand) (int64, error) {
	if s.attachments == nil {
		return 0, ErrNotFound
	}
	return s.attachments.Save(ctx, a, c, id, cmd)
}
func (s *MailDeliveryService) UploadAttachment(ctx context.Context, a models.StaffProfile, c, id int64, key, title string, ack bool, name string, r io.Reader) (models.CampaignDocument, error) {
	if s.attachments == nil {
		return models.CampaignDocument{}, ErrNotFound
	}
	return s.attachments.Upload(ctx, a, c, id, key, title, ack, name, r)
}
func (s *MailDeliveryService) CapturedAttachment(ctx context.Context, a models.StaffProfile, c, id, file int64) (maildelivery.Attachment, []byte, error) {
	m, e := s.Message(ctx, a, c, id)
	if e != nil {
		return maildelivery.Attachment{}, nil, e
	}
	f, raw, e := maildelivery.ExtractAttachment(m, file)
	if e != nil {
		return f, nil, ErrNotFound
	}
	return f, raw, nil
}
