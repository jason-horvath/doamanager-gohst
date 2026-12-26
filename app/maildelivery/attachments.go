package maildelivery

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
)

const MaxAttachmentBytes = 2 << 20
const MaxAttachments = 5
const MaxWireBytes = 6 << 20

type Attachment struct {
	FileID           int64  `json:"file_id"`
	DocumentID       int64  `json:"document_id"`
	LinkID           int64  `json:"link_id"`
	DocumentRevision int64  `json:"document_revision"`
	LinkProof        string `json:"link_proof"`
	Name             string `json:"name"`
	MIME             string `json:"mime"`
	Size             int64  `json:"size"`
	Digest           string `json:"sha256"`
	StorageKey       string `json:"-"`
	Valid            bool   `json:"-"`
}
type AttachmentBytes struct {
	File Attachment
	Data []byte
}
type Prepared struct {
	Proof   string
	Message Message
}
type AttachmentQuery struct {
	Query       string `json:"q"`
	Page        int    `json:"page"`
	HistoryPage int    `json:"history_page"`
}
type AttachmentCommand struct {
	Revision     int64        `json:"revision"`
	RequestKey   string       `json:"request_key"`
	Reason       string       `json:"reason"`
	Acknowledged bool         `json:"acknowledged"`
	Files        []Attachment `json:"files"`
}
type AttachmentEvent struct {
	Revision int64        `json:"revision"`
	Actor    string       `json:"actor"`
	Reason   string       `json:"reason"`
	At       string       `json:"at"`
	Files    []Attachment `json:"files"`
}
type AttachmentPage struct {
	Captured    bool              `json:"captured"`
	CampaignID  int64             `json:"campaign_id"`
	NoticeID    int64             `json:"notice_id"`
	Recipient   string            `json:"recipient"`
	Vendor      string            `json:"vendor"`
	State       string            `json:"state"`
	Revision    int64             `json:"revision"`
	Frozen      bool              `json:"frozen"`
	Selected    []Attachment      `json:"selected"`
	Candidates  []Attachment      `json:"candidates"`
	History     []AttachmentEvent `json:"history"`
	More        bool              `json:"has_more"`
	HistoryMore bool              `json:"history_more"`
	Query       AttachmentQuery   `json:"query"`
	RequestKey  string            `json:"-"`
}

// Attach wraps the already rendered multipart/alternative without changing plain mail captures.
func Attach(m Message, files []AttachmentBytes, cfg Config) (Message, error) {
	if len(files) == 0 {
		return m, nil
	}
	if len(files) > MaxAttachments {
		return m, ErrInvalid
	}
	parsed, e := mail.ReadMessage(bytes.NewReader(m.MIME))
	if e != nil {
		return m, e
	}
	original, e := io.ReadAll(parsed.Body)
	if e != nil {
		return m, e
	}
	var out bytes.Buffer
	for _, key := range []string{"From", "To", "Subject", "Date", "Message-ID", "MIME-Version", "Reply-To"} {
		if value := parsed.Header.Get(key); value != "" {
			fmt.Fprintf(&out, "%s: %s\r\n", key, value)
		}
	}
	boundary := "doa-files-" + Hash([]any{m.MessageID, m.Digest, filesMetadata(files)})[:40]
	fmt.Fprintf(&out, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", boundary)
	multi := multipart.NewWriter(&out)
	if e = multi.SetBoundary(boundary); e != nil {
		return m, e
	}
	part, e := multi.CreatePart(textproto.MIMEHeader{"Content-Type": {parsed.Header.Get("Content-Type")}})
	if e != nil {
		return m, e
	}
	part.Write(original)
	total := int64(0)
	m.Attachments = nil
	seen := map[int64]bool{}
	for _, file := range files {
		f := file.File
		total += f.Size
		if seen[f.FileID] || f.FileID < 1 || len(file.Data) == 0 || int64(len(file.Data)) != f.Size || total > MaxAttachmentBytes || Digest(file.Data) != f.Digest || !Text(f.Name, 200) {
			return m, ErrInvalid
		}
		seen[f.FileID] = true
		h := textproto.MIMEHeader{}
		mediaType, parameters, e := mime.ParseMediaType(f.MIME)
		if e != nil {
			mediaType = "application/octet-stream"
			parameters = map[string]string{}
		}
		parameters["name"] = f.Name
		h.Set("Content-Type", mime.FormatMediaType(mediaType, parameters))
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
		h.Set("Content-Transfer-Encoding", "base64")
		p, e := multi.CreatePart(h)
		if e != nil {
			return m, e
		}
		encoded := base64.StdEncoding.EncodeToString(file.Data)
		for len(encoded) > 0 {
			n := min(76, len(encoded))
			io.WriteString(p, encoded[:n]+"\r\n")
			encoded = encoded[n:]
		}
		m.Attachments = append(m.Attachments, f)
	}
	if e = multi.Close(); e != nil {
		return m, e
	}
	if out.Len() > MaxWireBytes {
		return m, fmt.Errorf("This email exceeds the 6 MiB retained mail limit; attach fewer files")
	}
	m.MIME = out.Bytes()
	m.Digest = Digest(m.MIME)
	if cfg.Provider == "sendgrid" {
		if e = FreezeSendGrid(&m, cfg); e != nil {
			return m, e
		}
		var body map[string]json.RawMessage
		if e = json.Unmarshal(m.ProviderRequest, &body); e != nil {
			return m, e
		}
		data := []map[string]string{}
		for _, f := range files {
			data = append(data, map[string]string{"content": base64.StdEncoding.EncodeToString(f.Data), "filename": f.File.Name, "type": attachmentMIME(f.File.MIME), "disposition": "attachment"})
		}
		raw, _ := json.Marshal(data)
		body["attachments"] = raw
		m.ProviderRequest, e = json.Marshal(body)
		if e != nil {
			return m, e
		}
		m.RequestDigest = Digest(m.ProviderRequest)
	}
	return m, nil
}
func filesMetadata(files []AttachmentBytes) []Attachment {
	out := []Attachment{}
	for _, f := range files {
		out = append(out, f.File)
	}
	return out
}
func SameAttachments(a, b []Attachment) bool { return Hash(a) == Hash(b) }

func ExtractAttachment(m Message, fileID int64) (Attachment, []byte, error) {
	var f Attachment
	for _, v := range m.Attachments {
		if v.FileID == fileID {
			f = v
		}
	}
	if f.FileID == 0 || Digest(m.MIME) != m.Digest {
		return f, nil, ErrInvalid
	}
	msg, e := mail.ReadMessage(bytes.NewReader(m.MIME))
	if e != nil {
		return f, nil, e
	}
	kind, params, e := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if e != nil || kind != "multipart/mixed" {
		return f, nil, ErrInvalid
	}
	parts := multipart.NewReader(msg.Body, params["boundary"])
	position := 0
	for {
		p, e := parts.NextRawPart()
		if e != nil {
			return f, nil, ErrInvalid
		}
		if p.Header.Get("Content-Transfer-Encoding") != "base64" {
			p.Close()
			continue
		}
		if position >= len(m.Attachments) {
			return f, nil, ErrInvalid
		}
		ref := m.Attachments[position]
		position++
		if ref.FileID != fileID {
			p.Close()
			continue
		}
		raw, e := io.ReadAll(io.LimitReader(base64.NewDecoder(base64.StdEncoding, p), MaxAttachmentBytes+1))
		p.Close()
		if e != nil || int64(len(raw)) != f.Size || Digest(raw) != f.Digest {
			return f, nil, ErrInvalid
		}
		return f, raw, nil
	}
}

func attachmentMIME(value string) string {
	kind, _, e := mime.ParseMediaType(value)
	if e != nil {
		return "application/octet-stream"
	}
	return kind
}
