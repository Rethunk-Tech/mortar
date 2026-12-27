package sharesvc

import "context"

// detachedPreview marks a preview's context as sync's own.
type detachedPreview struct{}

// PreviewPayload resolves a .mortar payload held in memory against the profile profileID ("" for none), for a caller
// that is not the import dialog: the dialog's own preview, and its progress count, are left alone.
//
//wails:ignore
func (s *Service) PreviewPayload(ctx context.Context, game, profileID string, data []byte) (Preview, error) {
	return s.previewBytes(context.WithValue(ctx, detachedPreview{}, true), game, data, profileID)
}
