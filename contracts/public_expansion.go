package contracts

import "encoding/json"

const LibraryCatalogSearch = "library.catalog.search"
const LibraryCatalogGet = "library.catalog.get"
const TeachingNoticesFulltext = "public.notices.fulltext"
const TeachingNoticesGet = "public.notices.get"
const CampusNewsArchive = "campus.news.archive"
const CampusNewsGet = "campus.news.get"
const CampusAnnouncementsList = "campus.announcements.list"
const CampusAnnouncementsGet = "campus.announcements.get"
const ShuttleRoutes = "life.shuttle.routes"
const ShuttleGet = "life.shuttle.get"

// PublicExpansionMetadata is appended by the central capability catalogue.
func PublicExpansionMetadata() []Capability {
	defs := []struct {
		id, title, category, group, service, provider, description string
		aliases                                                    []string
	}{
		{LibraryCatalogSearch, "检索图书馆馆藏", "library", "resources", "带你找书", "librarydiscovery", "匿名查询官方馆藏目录，按任意字段关键词分页返回书目及索书号；不读取个人搜索或借阅历史。", []string{"馆藏检索", "查书", "图书搜索"}},
		{LibraryCatalogGet, "查询馆藏与找书信息", "library", "resources", "带你找书", "librarydiscovery", "读取指定书目及每册馆藏地、源站借阅状态、索书号与在架位置；原样保留状态，不将未借出推断为可借。馆内路线只给官网入口。", []string{"馆藏地", "可借状态", "找书", "图书位置"}},
		{TeachingNoticesFulltext, "全文检索教务公告", "learning", "notices", "教务处", "campusnews", "使用教务处官方游客全文检索接口分页查询公开公告标题及摘要；不执行搜索点击跟踪，不抓取微信正文。", []string{"教务全文搜索", "教务通知检索"}},
		{TeachingNoticesGet, "读取教务公告正文", "learning", "notices", "教务处", "campusnews", "按已审核的站内文章标识读取公开正文与附件链接，不下载附件或访问任意URL。", []string{"教务通知正文", "教务公告内容"}},
		{CampusNewsArchive, "查询交大要闻归档", "campus", "news", "交大新闻网", "campusnews", "逐页读取交大要闻归档，保留官网顺序；query仅过滤当前归档页标题，全文搜索另有独立来源。", []string{"新闻归档", "历史新闻"}},
		{CampusNewsGet, "读取交大要闻正文", "campus", "news", "交大新闻网", "campusnews", "读取一个官网要闻文章的有界正文与公开链接，不执行脚本、加载图片或附件。", []string{"新闻正文", "交大要闻内容"}},
		{CampusAnnouncementsList, "查询学校通知通告归档", "campus", "news", "学校主页", "campusnews", "分页读取学校主页正式通知通告归档；不以新闻或院系通知替代校级归口通知。", []string{"学校通告", "校级通知"}},
		{CampusAnnouncementsGet, "读取学校通知通告正文", "campus", "news", "学校主页", "campusnews", "读取指定学校主页通告正文及附件链接，不下载附件或执行页面脚本。", []string{"校级通告正文", "学校通知内容"}},
		{ShuttleRoutes, "查询班车线路与运行条件", "life", "convenience", "后勤保障中心", "shuttle", "读取后勤当前班车查询正文，按线路提供运行条件、生效日期与官方时刻表图片链接。当前源站以图片发布发车时刻，结果明确部分接入，不提供未经核实的结构化时刻。", []string{"校车线路", "校园巴士", "班车时刻表"}},
		{ShuttleGet, "读取班车线路时刻来源", "life", "convenience", "后勤保障中心", "shuttle", "选择当前线路，读取对应运行规则和官方时刻表图片引用；不执行OCR、硬编码历史班次或保证当日运行。", []string{"班车方向", "校车运行时间"}},
	}
	out := []Capability{}
	for _, d := range defs {
		c := publicQuery(d.id, d.title, d.category, d.group, d.service, d.aliases, d.description)
		c.Provider = d.provider
		out = append(out, c)
	}
	return out
}

func PublicExpansionInputSchema(id string) json.RawMessage {
	p := map[string]any{"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100}, "cursor": map[string]any{"type": "string", "maxLength": 4096}}
	req := []string{}
	switch id {
	case LibraryCatalogSearch, TeachingNoticesFulltext:
		p["query"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 128}
		req = []string{"query"}
	case CampusNewsArchive, CampusAnnouncementsList:
		p["query"] = map[string]any{"type": "string", "maxLength": 128, "description": "仅筛选本次归档页标题，不是全站全文检索"}
	case ShuttleRoutes:
	case LibraryCatalogGet, TeachingNoticesGet, CampusNewsGet, CampusAnnouncementsGet, ShuttleGet:
		selector := map[string]any{"type": "string", "minLength": 1, "maxLength": 80, "description": "对应查询返回的source_id；不接受URL"}
		switch id {
		case LibraryCatalogGet:
			selector["pattern"] = "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$"
		case TeachingNoticesGet:
			selector["pattern"] = "^[1-9][0-9]{0,5}/[1-9][0-9]{0,9}$"
		case CampusNewsGet, CampusAnnouncementsGet:
			selector["pattern"] = "^[0-9]{8}/[1-9][0-9]{0,11}$"
		case ShuttleGet:
			selector["enum"] = []string{"minhang-xuhui", "minhang-zhangjiang", "minhang-campus", "minhang-north-campus"}
		}
		p = map[string]any{"item_id": selector}
		req = []string{"item_id"}
	default:
		return nil
	}
	b, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false, "properties": p, "required": req})
	return b
}
