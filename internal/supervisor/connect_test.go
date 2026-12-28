package supervisor

import (
	"strings"
	"testing"

	"krilvox/internal/model"
	"krilvox/internal/profiles"
)

func testProfile(id, name, route string) *profiles.Loaded {
	return &profiles.Loaded{Meta: model.ProfileMeta{
		ID: id, Name: name, Priority: 1, RouteOverride: []string{route},
	}}
}

func TestCheckRouteConflicts(t *testing.T) {
	running := testProfile("p-1", "Амстердам", "0.0.0.0/0")
	s := &Supervisor{
		profiles: []*profiles.Loaded{running, testProfile("p-2", "Дом", "10.0.0.0/8"), testProfile("p-3", "Работа", "0.0.0.0/0")},
		running:  map[string]*Running{"p-1": {ProfileID: "p-1"}},
	}

	// Тот же префикс, что у подключённого туннеля — ошибка с именем занявшего.
	if err := s.checkRouteConflicts(s.profiles[2]); err == nil {
		t.Fatal("expected conflict error for overlapping default route")
	} else if !strings.Contains(err.Error(), "Амстердам") || !strings.Contains(err.Error(), "0.0.0.0/0") {
		t.Fatalf("unexpected error text: %v", err)
	}

	// Непересекающиеся маршруты подключаются без ошибки.
	if err := s.checkRouteConflicts(s.profiles[1]); err != nil {
		t.Fatalf("unexpected error for disjoint routes: %v", err)
	}

	// Если конфликтующий профиль не подключён, ошибки нет.
	s.running = map[string]*Running{}
	if err := s.checkRouteConflicts(s.profiles[2]); err != nil {
		t.Fatalf("unexpected error without running tunnels: %v", err)
	}
}
