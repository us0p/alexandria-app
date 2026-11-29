package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/us0p/alexandria-app/internal/economy"
	"github.com/us0p/alexandria-app/internal/projection"
	"github.com/us0p/alexandria-app/internal/workspace"
)

// EconomyWorkspace is the economy side of an open Library: Daily Missions,
// the Shop, Achievements and celebrations. *workspace.Workspace satisfies
// it; a Workspace that does not (the in-memory one) has none of them.
type EconomyWorkspace interface {
	DailyMissions(ctx context.Context) (workspace.DailyMissions, error)
	SwapMission(ctx context.Context, from economy.MissionID) (workspace.DailyMissions, error)
	Shop(ctx context.Context) (workspace.Shop, error)
	BuyFreeze(ctx context.Context) (workspace.Shop, error)
	Achievements(ctx context.Context) ([]workspace.AchievementStatus, error)
	Celebrations(ctx context.Context) ([]workspace.Celebration, error)
	DismissCelebrations(ctx context.Context, keys []string) error
}

// TopicLeveler gives the Topic Level of every Topic.
type TopicLeveler interface {
	TopicLevels(ctx context.Context) (map[string]projection.TopicLevel, error)
}

func (s *Server) registerEconomy() {
	s.mux.HandleFunc("POST /missions/swap", s.handleSwapMission)
	s.mux.HandleFunc("POST /celebrations/dismiss", s.handleDismissCelebrations)
	// Progresso groups Conquistas (its first section) and the Shop.
	s.mux.HandleFunc("GET /progress", s.page(s.achievementsPage))
	s.mux.HandleFunc("GET /achievements", s.page(s.achievementsPage))
	s.mux.HandleFunc("GET /shop", s.page(s.shopPage))
	s.mux.HandleFunc("POST /shop/freeze", s.handleBuyFreeze)
}

func (s *Server) economyWorkspace() EconomyWorkspace {
	ew, _ := s.currentWorkspace().(EconomyWorkspace)
	return ew
}

// topicLevels returns the Topic Level of every Topic, or nil when the open
// Library has none.
func (s *Server) topicLevels(ctx context.Context) map[string]int {
	tl, ok := s.currentWorkspace().(TopicLeveler)
	if !ok {
		return nil
	}
	levels, err := tl.TopicLevels(ctx)
	if err != nil {
		s.log.Error("read topic levels", "err", err)
		return nil
	}
	out := make(map[string]int, len(levels))
	for topic, l := range levels {
		out[topic] = l.Level
	}
	return out
}

// dashboardEconomy is the economy on the "Hoje" dashboard.
type dashboardEconomy struct {
	Missions     *workspace.DailyMissions
	Celebrations []workspace.Celebration
	// Problem says the missions could not be read; Notice answers an
	// action on them.
	Problem string
	Notice  *notice
}

func (s *Server) dashboardEconomy(ctx context.Context) *dashboardEconomy {
	ew := s.economyWorkspace()
	if ew == nil {
		return nil
	}
	v := &dashboardEconomy{}
	m, err := ew.DailyMissions(ctx)
	if err != nil {
		s.log.Error("read daily missions", "err", err)
		v.Problem = "Não foi possível ler as Daily Missions."
		return v
	}
	v.Missions = &m
	if v.Celebrations, err = ew.Celebrations(ctx); err != nil {
		s.log.Error("read celebrations", "err", err)
	}
	return v
}

// todayWithMissionNotice is the "Hoje" dashboard with a notice about the
// Daily Missions.
func (s *Server) todayWithMissionNotice(problem *notice) appView {
	v := s.today(nil)
	if problem != nil && v.Today != nil && v.Today.Economy != nil {
		v.Today.Economy.Notice = problem
	}
	return v
}

func (s *Server) handleSwapMission(w http.ResponseWriter, r *http.Request) {
	ew := s.economyWorkspace()
	if ew == nil {
		s.show(w, r, s.today(infoNotice("Abra uma Library para ver as Daily Missions.")))
		return
	}
	var problem *notice
	if _, err := ew.SwapMission(r.Context(), economy.MissionID(r.FormValue("mission"))); err != nil {
		switch {
		case errors.Is(err, workspace.ErrSwapUsed):
			problem = infoNotice("A troca de hoje já foi usada.")
		case errors.Is(err, workspace.ErrCannotSwap):
			problem = infoNotice("Esta missão não pode ser trocada.")
		default:
			s.log.Error("swap mission", "err", err)
			problem = errorNotice("Não foi possível trocar a missão.")
		}
	}
	w.Header().Set("HX-Push-Url", "/")
	s.show(w, r, s.todayWithMissionNotice(problem))
}

func (s *Server) handleDismissCelebrations(w http.ResponseWriter, r *http.Request) {
	if ew := s.economyWorkspace(); ew != nil {
		if err := r.ParseForm(); err == nil {
			if err := ew.DismissCelebrations(r.Context(), r.PostForm["key"]); err != nil {
				s.log.Error("dismiss celebrations", "err", err)
			}
		}
	}
	w.Header().Set("HX-Push-Url", "/")
	s.show(w, r, s.today(nil))
}

// achievementsView is the "Conquistas" section of "Progresso".
type achievementsView struct {
	Notice      *notice
	Unavailable bool
	Groups      []achievementGroup
	Unlocked    int
	Total       int
}

// achievementGroup is one milestone with its tiers.
type achievementGroup struct {
	Group economy.Group
	Tiers []workspace.AchievementStatus
}

func (s *Server) achievementsPage(url.Values) appView {
	v := &achievementsView{}
	out := appView{Open: s.libraryOpen(), Screen: "progress", Achievements: v}
	ew := s.economyWorkspace()
	if ew == nil {
		v.Unavailable = true
		return out
	}
	as, err := ew.Achievements(context.Background())
	if err != nil {
		s.log.Error("read achievements", "err", err)
		v.Notice = errorNotice("Não foi possível ler as Conquistas.")
		return out
	}
	for _, a := range as {
		v.Total++
		if a.Unlocked {
			v.Unlocked++
		}
		if n := len(v.Groups); n > 0 && v.Groups[n-1].Group == a.Group {
			v.Groups[n-1].Tiers = append(v.Groups[n-1].Tiers, a)
			continue
		}
		v.Groups = append(v.Groups, achievementGroup{Group: a.Group, Tiers: []workspace.AchievementStatus{a}})
	}
	return out
}

// shopView is the Shop, the "Loja" section of "Progresso".
type shopView struct {
	Notice      *notice
	Unavailable bool
	Shop        workspace.Shop
	// Bought says a Streak Freeze was just bought.
	Bought bool
}

func (s *Server) shopPage(url.Values) appView {
	return s.shop(context.Background(), nil, false)
}

func (s *Server) shop(ctx context.Context, n *notice, bought bool) appView {
	v := &shopView{Notice: n, Bought: bought}
	out := appView{Open: s.libraryOpen(), Screen: "progress", Shop: v}
	ew := s.economyWorkspace()
	if ew == nil {
		v.Unavailable = true
		return out
	}
	shop, err := ew.Shop(ctx)
	if err != nil {
		s.log.Error("read shop", "err", err)
		if v.Notice == nil {
			v.Notice = errorNotice("Não foi possível abrir a Loja.")
		}
		v.Unavailable = true
		return out
	}
	v.Shop = shop
	return out
}

// refusalText says in Portuguese why a Streak Freeze cannot be bought.
func refusalText(err error) string {
	switch {
	case errors.Is(err, economy.ErrFreezeLimit):
		return "Você já tem o máximo de Streak Freezes."
	case errors.Is(err, economy.ErrInsufficientCoins):
		return "Coins insuficientes."
	case err == nil:
		return ""
	}
	return "Não foi possível comprar."
}

func (s *Server) handleBuyFreeze(w http.ResponseWriter, r *http.Request) {
	ew := s.economyWorkspace()
	if ew == nil {
		s.show(w, r, s.shop(r.Context(), nil, false))
		return
	}
	_, err := ew.BuyFreeze(r.Context())
	var n *notice
	switch {
	case err == nil:
	case errors.Is(err, economy.ErrFreezeLimit), errors.Is(err, economy.ErrInsufficientCoins):
		n = infoNotice("%s", refusalText(err))
	default:
		s.log.Error("buy freeze", "err", err)
		n = errorNotice("Não foi possível comprar o Streak Freeze.")
	}
	w.Header().Set("HX-Push-Url", "/shop")
	s.show(w, r, s.shop(r.Context(), n, err == nil))
}
