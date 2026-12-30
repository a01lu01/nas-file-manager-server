package store

import (
	"context"
	"encoding/hex"
	"errors"

	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

type MediaEncodingProfile = config.MediaEncodingProfile

func validMediaDigest(digest string) bool {
	if len(digest) != 64 || strings.ToLower(digest) != digest {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

func (s *Store) QueueMediaEncoding(ctx context.Context, owner, key string, expected Video, source VideoAsset, profile MediaEncodingProfile, now int64, targets ...string) (MediaCheck, bool, error) {
	if !profile.Valid() || source.SizeBytes <= 0 {
		return MediaCheck{}, false, ErrConflict
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MediaCheck{}, false, err
	}
	defer tx.Rollback()
	if err := settleMediaChecks(ctx, tx, now); err != nil {
		return MediaCheck{}, false, err
	}
	previous, err := scanMediaCheck(tx.QueryRowContext(ctx, "SELECT "+mediaCheckColumns+" FROM media_checks WHERE owner=? AND intent_key=?", owner, key))
	if err == nil {
		if previous.Kind != MediaKindEncode || previous.VideoID != expected.ID || previous.MappingRevision != expected.MappingRevision ||
			previous.Inputs.Profile != profile || previous.Inputs.TargetBindings != strings.Join(targets, ",") {
			return MediaCheck{}, false, ErrConflict
		}
		return previous, false, tx.Commit()
	}
	if !errors.Is(err, ErrNotFound) {
		return MediaCheck{}, false, err
	}
	video, err := checkReplacementVideo(ctx, tx, expected)
	if err != nil {
		return MediaCheck{}, false, err
	}
	asset := video.Asset
	asset.Path, asset.ReadParentIdentity = source.Path, source.ReadParentIdentity
	if asset != source {
		return MediaCheck{}, false, ErrConflict
	}
	last, err := scanVideoReplacement(tx.QueryRowContext(ctx, latestReplacementSQL, video.ID, video.Asset.RootID))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return MediaCheck{}, false, err
	}
	if last.State == VideoReplacementPending {
		return MediaCheck{}, false, ErrMediaCheckActive
	}
	return insertMediaCheck(ctx, tx, owner, key, MediaKindEncode, video, last.ID, MediaCheckInputs{Source: source, Profile: profile, TargetBindings: strings.Join(targets, ",")}, now)
}
