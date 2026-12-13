package app

import (
	"github.com/yingyx/sjtu-bridge/internal/capabilities"
	"github.com/yingyx/sjtu-bridge/internal/domain"
	"github.com/yingyx/sjtu-bridge/internal/engine"
	"github.com/yingyx/sjtu-bridge/internal/providers/campusai"
	"github.com/yingyx/sjtu-bridge/internal/providers/campusfeed"
	"github.com/yingyx/sjtu-bridge/internal/providers/campusnews"
	"github.com/yingyx/sjtu-bridge/internal/providers/campuspublic"
	"github.com/yingyx/sjtu-bridge/internal/providers/ids"
	"github.com/yingyx/sjtu-bridge/internal/providers/librarydiscovery"
	"github.com/yingyx/sjtu-bridge/internal/providers/publicindex"
	"github.com/yingyx/sjtu-bridge/internal/providers/publicinfo"
	"github.com/yingyx/sjtu-bridge/internal/providers/servicenav"
	"github.com/yingyx/sjtu-bridge/internal/providers/shuttle"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

func New(profile string) (*engine.Engine, func(), error) {
	client := transport.New()
	queries := campuspublic.New()
	feeds := campusfeed.New()
	buildings := ids.New()
	ai := campusai.New()
	indexes := publicindex.New()
	news := campusnews.New()
	library := librarydiscovery.New()
	buses := shuttle.New()
	close := func() {
		client.Close()
		queries.Close()
		feeds.Close()
		buildings.Close()
		ai.Close()
		indexes.Close()
		news.Close()
		library.Close()
		buses.Close()
	}
	definitions, err := capabilities.Public(map[string]domain.PublicReader{
		"publicinfo": publicinfo.New(client), "servicenav": servicenav.Provider{},
		"campuspublic": queries, "campusfeed": feeds, "ids": buildings,
		"campusai": ai, "publicindex": indexes,
		"campusnews": news, "librarydiscovery": library, "shuttle": buses,
	})
	if err != nil {
		close()
		return nil, func() {}, err
	}
	core, err := engine.New(profile, definitions)
	if err != nil {
		close()
		return nil, func() {}, err
	}
	return core, close, nil
}
