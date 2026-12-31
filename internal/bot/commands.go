package bot

import (
	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
	"github.com/wiothemilo-lang/Umagpbot/internal/search"
)

const NewFeatureCount = 48

type Definition struct {
	Command        *discordgo.ApplicationCommand
	Admin, Private bool
	Feature        int
}

func option(t discordgo.ApplicationCommandOptionType, name, description string, required bool) *discordgo.ApplicationCommandOption {
	return &discordgo.ApplicationCommandOption{Type: t, Name: name, Description: description, Required: required}
}
func text(name, desc string, required bool) *discordgo.ApplicationCommandOption {
	return option(discordgo.ApplicationCommandOptionString, name, desc, required)
}
func boundedText(name, desc string, required bool, limit int) *discordgo.ApplicationCommandOption {
	o := text(name, desc, required)
	o.MaxLength = limit
	return o
}
func number(name, desc string, required bool) *discordgo.ApplicationCommandOption {
	return option(discordgo.ApplicationCommandOptionInteger, name, desc, required)
}
func member(required bool) *discordgo.ApplicationCommandOption {
	return option(discordgo.ApplicationCommandOptionUser, "thanh_vien", "Thành viên", required)
}
func channel(required bool) *discordgo.ApplicationCommandOption {
	o := option(discordgo.ApplicationCommandOptionChannel, "kenh", "Kênh văn bản", required)
	o.ChannelTypes = []discordgo.ChannelType{discordgo.ChannelTypeGuildText}
	return o
}
func role(name string) *discordgo.ApplicationCommandOption {
	return option(discordgo.ApplicationCommandOptionRole, name, "Role được nhắc đến (bỏ trống để tắt)", false)
}
func choices(o *discordgo.ApplicationCommandOption, values ...string) *discordgo.ApplicationCommandOption {
	for _, v := range values {
		o.Choices = append(o.Choices, &discordgo.ApplicationCommandOptionChoice{Name: v, Value: v})
	}
	return o
}
func integerChoices(o *discordgo.ApplicationCommandOption, values ...int) *discordgo.ApplicationCommandOption {
	for _, v := range values {
		name := "1 lượt (150 Carats)"
		if v == 10 {
			name = "10 lượt (1.500 Carats)"
		}
		o.Choices = append(o.Choices, &discordgo.ApplicationCommandOptionChoice{Name: name, Value: v})
	}
	return o
}
func Definitions() []Definition {
	var defs []Definition
	add := func(name, description string, admin, private bool, feature int, options ...*discordgo.ApplicationCommandOption) {
		c := &discordgo.ApplicationCommand{Name: name, Description: description, Options: options}
		if admin {
			permission := int64(discordgo.PermissionAdministrator)
			c.DefaultMemberPermissions = &permission
			disabled := false
			c.DMPermission = &disabled
		}
		defs = append(defs, Definition{c, admin, private, feature})
	}
	add("ask", "Hỏi Gemini về Uma, tự tra tin gần đây. Dùng /ask-web để tìm trên web hoặc đọc link", false, false, 0, text("cau_hoi", "Câu hỏi của bạn · câu trả lời hiện trong kênh", true))
	add("uma-profile", "Tra cứu hồ sơ nhân vật kèm ảnh", false, false, 0, text("ten_nhan_vat", "Tên nhân vật", true))
	add("uma-banner", "Xem banner nhân vật và Support đang mở ở JP, kèm giờ kết thúc tại Việt Nam", false, false, 0)
	add("uma-event", "Xem các sự kiện và thông báo mới", false, false, 0)
	add("uma-birthday", "Tra sinh nhật nhân vật, mặc định hôm nay", false, false, 0, number("ngay", "Ngày (1–31)", false), number("thang", "Tháng (1–12)", false))
	add("uma-pool", "Xem bể nhân vật và trạng thái đồng bộ", false, false, 0)
	add("uma-build", "Gợi ý cách build chỉ số và Support Card", false, false, 0, text("ten_nhan_vat", "Tên nhân vật", true), choices(text("cu_ly", "Cự ly", false), "Sprint", "Mile", "Medium", "Long"))
	add("uma-skill", "Giải thích hiệu ứng và điều kiện kỹ năng", false, false, 0, text("ten_skill", "Tên kỹ năng", true))
	add("uma-translate", "Dịch văn bản Nhật/Anh sang tiếng Việt", false, false, 0, text("van_ban", "Văn bản cần dịch", true))
	add("daily", "Điểm danh nhận 3.000 Carats mỗi ngày", false, false, 0)
	add("uma-gacha", "Scout 1 hoặc 10 lượt kèm ảnh kết quả", false, false, 0, integerChoices(number("so_luot", "Số lượt Scout", false), 1, 10))
	add("uma-collection", "Thẻ hồ sơ và bộ sưu tập nhân vật", false, false, 0, member(false))
	add("uma-race", "Mở đua ngựa đặt cược Carats, thắng nhận x3", false, false, 0, number("tien_cuoc", "Mức cược (100–5.000)", false))
	add("uma-guess", "Đoán nhân vật qua ảnh, đúng đầu tiên +200 Carats", false, false, 0)
	add("uma-quiz", "Trắc nghiệm Umamusume, đúng +100 Carats", false, false, 0)
	add("uma-rank", "Bảng xếp hạng Quiz và nhân vật 3★", false, false, 0)
	add("my-bookmarks", "Xem các bản tin đã lưu", false, true, 0)
	add("admin-sync-pool", "Đồng bộ lại pool từ Umapyoi", true, true, 0)
	add("admin-clear", "Xóa nhanh 1–100 tin nhắn trong kênh", true, true, 0, number("so_luong", "Số tin cần kiểm tra/xóa (1–100)", true), member(false))
	add("admin-lock", "Khóa chat cho role everyone trong kênh", true, false, 0, text("ly_do", "Lý do", false))
	add("admin-unlock", "Mở lại chat cho role everyone trong kênh", true, false, 0)
	add("admin-slowmode", "Đặt chế độ chat chậm (0 để tắt)", true, false, 0, number("giay", "Số giây (0–21.600)", true))
	add("admin-timeout", "Tạm cấm chat một thành viên", true, false, 0, member(true), number("phut", "Số phút (1–40.320)", true), text("ly_do", "Lý do", false))
	add("admin-announce", "Mở form soạn thông báo Embed", true, true, 0, channel(false), role("ping_role"))
	add("admin-giveaway", "Giveaway có nút tham gia và tự bốc thăm", true, false, 0, text("phan_thuong", "Tên phần thưởng", true), number("so_phut", "Thời gian (1–1.440 phút)", true), number("so_nguoi_thang", "Số người thắng (1–10)", false))
	add("admin-carats", "Cộng, trừ hoặc đặt số dư Carats", true, true, 0, choices(text("hanh_dong", "Thao tác", true), "add", "remove", "set"), member(true), number("so_luong", "Số Carats không âm", true))
	add("admin-gift-all", "Tặng Carats cho các hồ sơ đã tham gia", true, false, 0, number("so_luong", "Carats mỗi người", true), text("ly_do", "Lời nhắn", false))
	add("admin-log", "Cài kênh nhật ký quản trị, bỏ trống để tắt", true, true, 0, channel(false))
	add("admin-backup", "Gửi bản sao SQLite nhất quán qua DM", true, true, 0)
	add("news-digest", "Tóm tắt tin Umamusume gần đây", false, false, 0)
	add("news-search", "Tìm bản tin theo từ khóa", false, false, 0, text("tu_khoa", "Từ khóa", true))
	add("news-test", "Xem trước một bản tin", true, false, 0)
	add("news-check", "Quét và đăng tin mới ngay", true, true, 0)
	add("news-toggle", "Bật/tắt một nguồn tin", true, true, 0, choices(text("nguon", "Mã nguồn", true), "uma-official", "game8-uma", "yt-nosoydarku", "yt-atlasum4", "x-umamusume-eng", "x-uma-musu", "fb-umamusume-eng"), choices(text("trang_thai", "Trạng thái", true), "on", "off"))
	add("news-channel", "Đổi kênh đăng tin", true, true, 0, channel(true))
	add("news-ping", "Cài role được ping, bỏ trống để tắt", true, true, 0, role("role"))
	add("news-settings", "Cấu hình thread, digest và sinh nhật", true, true, 0, choices(text("auto_thread", "Tự tạo thread", false), "on", "off"), choices(text("auto_digest", "Bản tin cuối ngày", false), "on", "off"), choices(text("auto_birthday", "Thông báo sinh nhật", false), "on", "off"), number("gio_digest", "Giờ gửi theo UTC+7 (0–23)", false))
	add("news-sources", "Danh sách và tình trạng 7 nguồn tin", false, true, 0)
	add("news-status", "Trạng thái tin tức và lịch tự động", false, true, 0)
	add("news-help", "Danh sách lệnh và hướng dẫn", false, true, 0)
	add("uma-wallet", "Xem số dư Carats của bạn hoặc thành viên", false, true, 1, member(false))
	add("uma-gift", "Tặng Carats cho một thành viên", false, true, 2, member(true), number("so_luong", "Carats (1–1.000.000)", true))
	add("uma-history", "20 giao dịch Carats gần nhất của bạn", false, true, 3)
	add("uma-streak", "Chuỗi điểm danh hiện tại và kỷ lục", false, true, 4)
	add("uma-achievements", "Xem các thành tựu đã đạt", false, true, 5, member(false))
	add("uma-favorite", "Thêm/bỏ nhân vật yêu thích, tối đa 6", false, true, 6, text("ten_nhan_vat", "Nhân vật đã sở hữu; bỏ trống để xem", false))
	add("uma-wishlist", "Thêm/bỏ nhân vật trong danh sách mong muốn", false, true, 7, text("ten_nhan_vat", "Nhân vật; bỏ trống để xem", false))
	add("uma-missing", "Xem nhân vật còn thiếu trong bộ sưu tập", false, true, 8)
	add("uma-stats", "Thống kê Scout hoặc xem số sao, mảnh và 5 chỉ số của một nhân vật", false, true, 9, text("ten_nhan_vat", "Tên nhân vật đã sở hữu; bỏ trống để xem tổng quan", false))
	add("uma-pulls", "Xem 10 đợt Scout gần nhất", false, true, 10)
	add("uma-compare", "So bộ sưu tập của bạn với thành viên", false, true, 11, member(true))
	add("uma-shop", "Cửa hàng danh hiệu bằng Carats trong game", false, true, 12)
	add("uma-buy", "Mua một danh hiệu bằng Carats", false, true, 13, text("vat_pham", "Mã vật phẩm trong /uma-shop", true))
	add("uma-inventory", "Xem danh hiệu đã mua", false, true, 14)
	add("uma-title", "Trang bị danh hiệu, none để bỏ", false, true, 15, text("vat_pham", "Mã danh hiệu đã mua hoặc none", true))
	add("uma-work", "Làm việc nhận Carats, mỗi 4 giờ", false, true, 16)
	add("uma-quests", "Xem nhiệm vụ cộng đồng hôm nay", false, true, 17)
	add("uma-claim", "Nhận thưởng nhiệm vụ đã hoàn thành", false, true, 18, choices(text("nhiem_vu", "Nhiệm vụ", true), "daily", "scout", "quiz", "work"))
	add("uma-train", "Tập một chỉ số, 100 Carats/lượt, mỗi ngày một lần", false, true, 19, text("ten_nhan_vat", "Nhân vật bạn sở hữu", true), choices(text("chi_so", "Bỏ trống để tự chọn chỉ số thấp nhất", false), domain.TrainingFocus[:]...))
	add("uma-train-rank", "Bảng xếp hạng điểm huấn luyện", false, false, 20)
	add("remind", "Nhắc việc qua DM, tối đa 10 nhắc đang chờ", false, true, 21, number("phut", "Sau bao nhiêu phút (1–43.200)", true), text("noi_dung", "Nội dung riêng tư, tối đa 500 ký tự", true))
	add("reminders", "Xem các nhắc việc đang chờ", false, true, 22)
	add("remind-cancel", "Hủy một nhắc việc của bạn", false, true, 23, text("ma", "Mã từ /reminders", true))
	add("poll", "Tạo bình chọn 2–5 lựa chọn", false, false, 24, text("cau_hoi", "Câu hỏi", true), text("lua_chon", "Phân cách các lựa chọn bằng dấu |", true), number("phut", "Thời gian (1–1.440 phút)", false))
	add("poll-results", "Xem kết quả một bình chọn trong server", false, false, 25, text("ma", "Mã bình chọn", true))
	add("bookmark-remove", "Xóa một bản tin đã lưu theo số thứ tự", false, true, 26, number("so_thu_tu", "Số thứ tự trong /my-bookmarks", true))
	add("feedback", "Gửi góp ý riêng cho quản trị server", false, true, 27, text("noi_dung", "Góp ý, tối đa 1.000 ký tự", true))
	add("admin-feedback", "Xem 20 góp ý gần nhất của server này", true, true, 28)
	add("my-data", "Xuất hồ sơ và lịch sử riêng của bạn ra JSON", false, true, 29)
	add("bot-health", "Độ trễ Gateway, uptime và tình trạng xử lý", false, true, 30)
	add("uma-home", "Mở bảng cá nhân với điểm danh, công việc và thưởng", false, true, 31)
	add("uma-help", "Tìm lệnh theo nhóm bằng menu trợ giúp", false, true, 32)
	add("uma-search", "Tìm tên nhân vật trong pool hiện tại", false, true, 33, text("tu_khoa", "Một phần tên nhân vật, tối đa 60 ký tự", true))
	filter := text("bo_loc", "Nhóm nhân vật", false)
	for _, item := range collectionFilters {
		filter.Choices = append(filter.Choices, &discordgo.ApplicationCommandOptionChoice{Name: item.label, Value: item.value})
	}
	add("uma-collection-list", "Duyệt nhân vật, xem chỉ số, tập luyện và nâng sao", false, true, 34, filter)
	add("uma-cooldowns", "Xem lịch điểm danh, công việc và huấn luyện", false, true, 35)
	add("uma-claim-all", "Nhận mọi thưởng nhiệm vụ đã hoàn thành trong ngày", false, true, 36)
	add("uma-goal", "Đặt hoặc xem mục tiêu tiết kiệm Carats", false, true, 37, number("carats", "Mục tiêu; 0 để bỏ, bỏ trống để xem", false))
	add("remind-edit", "Đổi thời gian hoặc nội dung nhắc việc đang chờ", false, true, 38, text("ma", "Mã trong /reminders", true), number("phut", "Nhắc sau 1–43.200 phút kể từ bây giờ", false), text("noi_dung", "Nội dung mới, tối đa 500 ký tự", false))
	add("poll-close", "Đóng sớm poll của bạn hoặc poll do bạn quản trị", false, true, 39, text("ma", "Mã poll trong kênh hiện tại", true))
	add("poll-retract", "Rút phiếu của bạn khỏi poll đang mở", false, true, 40, text("ma", "Mã poll trong kênh hiện tại", true))
	add("uma-pity", "Xem còn tối đa bao nhiêu lượt Scout để nhận nhân vật 3★", false, true, 41)
	add("uma-shards", "Xem mảnh nhân vật và những ai đã đủ mảnh để nâng sao", false, true, 42, text("ten_nhan_vat", "Tên nhân vật; bỏ trống để xem tất cả nhân vật có mảnh", false))
	add("uma-upgrade", "Xem trước chi phí nâng sao bằng mảnh và xác nhận bằng nút", false, true, 43, text("ten_nhan_vat", "Tên nhân vật; bỏ trống để xem các nhân vật đủ mảnh", false))
	scope := func() *discordgo.ApplicationCommandOption {
		return choices(text("nguon", "web: tìm trên Internet · Global hoặc JP: thông báo game theo máy chủ", false), "web", "Global", "JP")
	}
	add("ask-web", "Hỏi Gemini kèm nguồn và giờ tra cứu hoặc đọc một trang HTTPS. Chỉ bạn thấy kết quả", false, true, 44,
		boundedText("cau_hoi", "Chỉ nhập nội dung công khai. Nếu bỏ trống từ khóa, bot có thể tìm bằng câu hỏi này", true, search.MaxQuestion),
		boundedText("tu_khoa", "Từ khóa gửi tới Mwmbl và Wikipedia khi tìm web, ví dụ Umamusume Pretty Derby", false, search.MaxKeywords),
		boundedText("link", "Một bài viết HTTPS công khai để Gemini đọc. Bỏ trống từ khóa và nguồn khi dùng link", false, 480), scope())
	add("web-search", "Tìm tối đa 5 nguồn trên web hoặc tin game, không dùng lượt Gemini", false, true, 45,
		boundedText("tu_khoa", "Từ khóa công khai để tìm trên Mwmbl và Wikipedia hoặc tra tin game", true, search.MaxKeywords), scope())
	add("uma-team", "Xem hoặc đổi đội hình 3 nhân vật. Có thể chọn bằng menu hoặc nhập đủ 3 tên", false, true, 46,
		text("nuoc_rut", "Chặng 1 · ưu tiên Speed và Power", false), text("trung_binh", "Chặng 2 · ưu tiên Power và Wisdom", false), text("duong_dai", "Chặng 3 · ưu tiên Stamina và Guts", false))
	add("uma-pvp", "Mời một thành viên đua 3 chặng tính điểm giải tuần. Cả hai phải có đội hình", false, false, 47, member(true))
	add("uma-league", "Xem bảng xếp hạng và các trận của bạn trong giải tuần của server", false, true, 48, choices(text("tuan", "Mặc định là tuần này, tính từ thứ Hai lúc 00:00 giờ Việt Nam", false), "này", "trước"))
	return defs
}
