package servicecatalog

import "github.com/yingyx/sjtu-bridge/contracts"

func expandedQueryRecords() []record {
	var out []record
	for _, t := range []struct {
		id, title, purpose, category, group, url string
		caps                                     []string
		limits                                   []string
	}{
		{"acmoj", "ACMOJ 课程与编程作业", "查询本人可见课程、题单、题目、评测信息及独立获准的提交代码和附件。", "learning", "courses", "https://acm.sjtu.edu.cn/OnlineJudge/", contracts.AcmojIDs(), []string{"使用独立个人访问令牌；权限由站点 scope 和 Bridge 精确资源授权共同限定。", "不执行加入/退出班级或题单、提交代码或中止评测；不管理令牌。"}},
		{"campus-shuttle", "校车与校园巴士", "查询后勤当前线路、运行条件、生效说明及官方时刻表图片。", "life", "convenience", "https://houqin.sjtu.edu.cn/web/fwdh/jtzn", []string{contracts.ShuttleRoutes, contracts.ShuttleGet}, []string{"源站发车时间使用图片；当前返回官方图片链接和正文规则，结构化班次尚未接入。", "不代理订车，不保证节假日及临时调整；出行前核对官网。"}},
	} {
		out = append(out, record{entry: contracts.ServiceEntry{ID: t.id, Title: t.title, Purpose: t.purpose, Service: t.title, Primary: path(t.category, t.group), Audience: "校园服务用户；个人查询须核验本人账号并独立授权", Aliases: []string{t.title}, Keywords: []string{t.title}, SupportedCapabilityIDs: t.caps, Destinations: []contracts.ServiceDestination{{Title: t.title + "官网", URL: t.url, Kind: "portal", RelatedCapabilityIDs: t.caps}}, Sources: []contracts.NavigationSource{{Title: "官方接口与当前页面核对", URL: t.url}}, VerifiedAt: "2026-10-28", ManualLimitations: t.limits}})
	}
	return out
}
