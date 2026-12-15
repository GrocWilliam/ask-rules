package index_test

import (
	"context"
	"testing"
	"time"

	"ask-rules-server/internal/index"
	"ask-rules-server/internal/store"
)

type blockingLogRepo struct {
	release <-chan struct{}
}

func (r blockingLogRepo) GetRecent(context.Context, int) ([]*store.LogEntry, error) {
	return nil, nil
}

func (r blockingLogRepo) Save(context.Context, *store.LogEntry) error {
	<-r.release
	return nil
}

func TestTerminalEventsAreSentBeforeSavingLogs(t *testing.T) {
	tests := []struct {
		name string
		run  func(store.LogRepository, func(string, map[string]interface{})) error
	}{
		{
			name: "import",
			run: func(logRepo store.LogRepository, emit func(string, map[string]interface{})) error {
				gameRepo := &mockGameRepo{
					findByNameFunc: func(context.Context, string) (*store.Game, error) {
						return nil, store.ErrGameNotFound
					},
				}
				svc := index.NewService(gameRepo, &mockSectionRepo{}, &mockPipeline{}, logRepo)
				return svc.Import(context.Background(), &index.ImportRequest{
					GameName:       "Catan",
					PreCopiedPaths: []string{"catan/rules.pdf"},
					OnEvent:        emit,
				})
			},
		},
		{
			name: "reprocess",
			run: func(logRepo store.LogRepository, emit func(string, map[string]interface{})) error {
				svc := index.NewService(
					&mockGameRepo{findByIDFunc: func(context.Context, string) (*store.Game, error) {
						return &store.Game{ID: "catan", Name: "Catan", Stats: map[string]interface{}{"files": []interface{}{"catan/rules.pdf"}}}, nil
					}},
					&mockSectionRepo{},
					&mockPipeline{},
					logRepo,
				)
				return svc.Reprocess(context.Background(), &index.ReprocessRequest{GameID: "catan", OnEvent: emit})
			},
		},
		{
			name: "reprocess all",
			run: func(logRepo store.LogRepository, emit func(string, map[string]interface{})) error {
				gameRepo := &mockGameRepo{
					listFunc: func(context.Context) ([]*store.GameWithStats, error) {
						return []*store.GameWithStats{{
							Game: store.Game{ID: "catan", Name: "Catan", Stats: map[string]interface{}{"files": []interface{}{"catan/rules.pdf"}}},
						}}, nil
					},
				}
				svc := index.NewService(gameRepo, &mockSectionRepo{}, &mockPipeline{}, logRepo)
				svc.ReprocessAll(context.Background(), nil, emit)
				return nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			releaseLog := make(chan struct{})
			complete := make(chan struct{}, 1)
			result := make(chan error, 1)
			logRepo := blockingLogRepo{release: releaseLog}

			go func() {
				result <- tt.run(logRepo, func(event string, _ map[string]interface{}) {
					if event == "complete" {
						complete <- struct{}{}
					}
				})
			}()

			select {
			case <-complete:
			case <-time.After(5 * time.Second):
				t.Error("complete event was blocked by log persistence")
			}
			close(releaseLog)

			select {
			case err := <-result:
				if err != nil {
					t.Errorf("operation failed: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("operation did not return after log persistence was released")
			}
		})
	}
}
