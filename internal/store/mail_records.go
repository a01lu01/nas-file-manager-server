package store

import "context"

// Mail reporting projects only delivery metadata. Never select a recipient,
// password, template, digest or idempotency key into the HTTP result.
type Delivery struct {
	ID        string `json:"id"`
	Operation string `json:"operation"`
	Name      string `json:"username"`
	AccountID string `json:"account_id,omitempty"`
	BatchID   string `json:"batch_id,omitempty"`
	Created   int64  `json:"created_ms"`
	Stamp     int64  `json:"mail_stamp,omitempty"`
	State     string `json:"mail"`
}
type DeliveryFilter struct {
	Owner, Name, AccountID, Mail, Business, OpeningKey, ChangeKey string
	From, Until, Stale                                            int64
	Offset                                                        int
}

func (s *Store) Deliveries(ctx context.Context, f DeliveryFilter) ([]Delivery, error) {
	rows, e := s.db.QueryContext(ctx, `WITH records AS (
 SELECT value->>'id' id,value->>'operation' op,value->>'username' name,coalesce(value->>'$.account.id','') aid,'' batch,
 value->>'created_ms' created,coalesce(value->>'mail_attempt_ms',0) stamp,value->>'mail' mail
 FROM metadata WHERE (key GLOB 'account_change/*' OR key GLOB 'account_opening/*')
 AND json_valid(value) AND value->>'actor'=?1 AND (?2='' OR key=?3 OR key=?4)
 UNION ALL
 SELECT i.id,'batch',i.username,i.account_id,b.id,i.created_ms,i.updated_ms,i.mail_step
 FROM nas_account_batches b JOIN nas_account_batch_items i ON b.id=i.batch_id
 WHERE b.owner=?1 AND (?2='' OR b.idempotency_key=?2)
 ), normalized AS (
 SELECT *,CASE WHEN mail='sending' AND stamp<=?5 THEN 'needs_verification' ELSE mail END AS delivery FROM records
 )
 SELECT id,op,name,aid,batch,created,CASE WHEN delivery IN ('failed','needs_verification') THEN stamp ELSE 0 END,delivery
 FROM normalized WHERE (?6='' OR name=?6) AND (?7='' OR aid=?7) AND (?8='' OR delivery=?8)
 AND created>=?9 AND (?10=0 OR created<?10)
 ORDER BY created DESC,id DESC LIMIT 51 OFFSET ?11`, f.Owner, f.Business, f.OpeningKey, f.ChangeKey, f.Stale, f.Name, f.AccountID, f.Mail, f.From, f.Until, f.Offset)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		var v Delivery
		if e = rows.Scan(&v.ID, &v.Operation, &v.Name, &v.AccountID, &v.BatchID, &v.Created, &v.Stamp, &v.State); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
