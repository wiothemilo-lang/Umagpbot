# 30 tính năng mới

Các tính năng dưới đây được chọn cho bot cộng đồng Umamusume. Chúng dùng chung
hồ sơ Carats hiện có; dữ liệu được lưu trong SQLite. Đây là danh sách 30 lệnh
bổ sung bên cạnh 40 lệnh gốc.

| # | Lệnh | Chức năng và giới hạn |
| --- | --- | --- |
| 1 | `/uma-wallet` | Xem số dư của bạn hoặc thành viên; phản hồi riêng tư. |
| 2 | `/uma-gift` | Chuyển 1–1.000.000 Carats cho thành viên; hai số dư thay đổi trong cùng transaction. |
| 3 | `/uma-history` | 20 giao dịch Carats gần nhất, gồm số dư sau giao dịch. |
| 4 | `/uma-streak` | Chuỗi điểm danh và kỷ lục; ngày tính theo UTC+7. |
| 5 | `/uma-achievements` | Thành tựu Scout, bộ sưu tập, quiz, điểm danh và huấn luyện. |
| 6 | `/uma-favorite` | Thêm/bỏ tối đa 6 nhân vật đã sở hữu; ưu tiên hiển thị trên thẻ sưu tập. |
| 7 | `/uma-wishlist` | Thêm/bỏ tối đa 30 nhân vật mong muốn; báo khi Scout trúng. |
| 8 | `/uma-missing` | Các nhân vật trong pool hiện tại mà bạn chưa sở hữu. |
| 9 | `/uma-stats` | Thống kê bộ sưu tập, Scout và huấn luyện. |
| 10 | `/uma-pulls` | 10 đợt Scout gần nhất từ khi chạy bản Go. |
| 11 | `/uma-compare` | Các nhân vật chung và riêng của hai bộ sưu tập. |
| 12 | `/uma-shop` | Cửa hàng 5 danh hiệu trang trí hồ sơ. |
| 13 | `/uma-buy` | Mua danh hiệu bằng Carats; mỗi danh hiệu mua một lần. |
| 14 | `/uma-inventory` | Xem các danh hiệu đã mua. |
| 15 | `/uma-title` | Trang bị danh hiệu; `none` để bỏ. |
| 16 | `/uma-work` | Nhận ngẫu nhiên 400–800 Carats, mỗi 4 giờ. |
| 17 | `/uma-quests` | Nhiệm vụ daily, Scout 10 lượt, trả lời đúng, làm việc; reset theo UTC+7. |
| 18 | `/uma-claim` | Nhận thưởng nhiệm vụ, mỗi nhiệm vụ một lần/ngày. |
| 19 | `/uma-train` | Tốn 100 Carats, nhận 1–10 điểm cho một Uma đã sở hữu; mỗi người một lần/ngày. |
| 20 | `/uma-train-rank` | Top 10 tổng điểm huấn luyện. |
| 21 | `/remind` | Nhắc việc riêng qua DM sau 1–43.200 phút; tối đa 10 nhắc đang chờ/người. |
| 22 | `/reminders` | Xem mã và lịch nhắc việc đang chờ của bạn. |
| 23 | `/remind-cancel` | Hủy nhắc việc thuộc tài khoản của bạn. |
| 24 | `/poll` | Bình chọn 2–5 lựa chọn, phân cách bằng `\|`; thời gian 1–1.440 phút, mặc định 10 phút. |
| 25 | `/poll-results` | Kết quả theo mã trong đúng kênh tạo bình chọn; mỗi người được đổi một phiếu. |
| 26 | `/bookmark-remove` | Xóa bookmark theo số trong `/my-bookmarks`. |
| 27 | `/feedback` | Góp ý riêng 1–1.000 ký tự cho quản trị server; một lần/phút/người. |
| 28 | `/admin-feedback` | Quản trị viên xem 20 góp ý gần nhất trong server hiện tại. |
| 29 | `/my-data` | Xuất riêng hồ sơ, 20 giao dịch và 10 đợt Scout gần nhất ra JSON. |
| 30 | `/bot-health` | Uptime, độ trễ Gateway, heap Go, số interaction và tình trạng xử lý. |

## Quy tắc

- Carats là tiền ảo trong bot, không quy đổi tiền thật.
- Thưởng nhiệm vụ: daily 200, Scout 300, quiz/đoán ảnh 200, work 150 Carats.
- Điểm huấn luyện phục vụ bảng xếp hạng; không thay đổi xác suất Scout hoặc đua.
- Dữ liệu cũ không có lịch sử giao dịch/Scout chi tiết hay lịch sử chuỗi điểm
  danh. Các thống kê mới bắt đầu tích lũy từ bản Go.
- Bình chọn và Giveaway tối đa 10.000 người; cuộc đua tối đa 500 người cược.
- Tối đa 3 phiên chưa kết thúc cùng loại/người, ngoại trừ nhắc việc có mức 10.
- Phiên đã kết thúc được dọn sau 7 ngày; `/poll-results` chỉ có dữ liệu trong
  thời gian đó. Khóa chống xử lý trùng interaction được giữ 90 ngày.
- Lịch nhắc, phiếu bình chọn, cược và Giveaway được lưu qua lần khởi động lại.
  Các bảo đảm gửi tin qua mạng được mô tả trong [hướng dẫn vận hành](OPERATIONS.md).
- Danh sách dài quá giới hạn Embed được kèm đầy đủ trong file văn bản riêng,
  gồm danh sách nhân vật còn thiếu, lịch sử hoặc góp ý.

## 40 lệnh được chuyển từ Python

`ask`, `uma-profile`, `uma-banner`, `uma-event`, `uma-birthday`, `uma-pool`,
`uma-build`, `uma-skill`, `uma-translate`, `daily`, `uma-gacha`, `uma-collection`,
`uma-race`, `uma-guess`, `uma-quiz`, `uma-rank`, `my-bookmarks`, `admin-sync-pool`,
`admin-clear`, `admin-lock`, `admin-unlock`, `admin-slowmode`, `admin-timeout`,
`admin-announce`, `admin-giveaway`, `admin-carats`, `admin-gift-all`, `admin-log`,
`admin-backup`, `news-digest`, `news-search`, `news-test`, `news-check`,
`news-toggle`, `news-channel`, `news-ping`, `news-settings`, `news-sources`,
`news-status`, `news-help`.

Tên, thứ tự, kiểu, yêu cầu bắt buộc và choices của option được đối chiếu bằng
`go run ./tools/check-compatibility` với hợp đồng 40 lệnh trích từ AST Python
gốc. `--verify-history` kiểm tra SHA-256 của mã gốc trong Git. Kiểm tra này
không chứng minh mọi hành vi Discord tương đương; xem các khác biệt trong README.
