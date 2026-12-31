# 83 lệnh Discord của UmaGP

## Scout và huấn luyện trong v2.1.0

Gõ `/uma-home` trong kênh có bot. Bảng này chỉ mình bạn thấy. Nếu chưa có
nhân vật, dùng `/uma-gacha` và chọn `so_luot` là **1** (150 Carats) hoặc **10**
(1.500 Carats). Lệnh mặc định quay 10 lượt. Bấm một nút Scout sẽ quay và
trừ Carats ngay theo giá ghi trên nút.

- **Bảo đảm 3★**: tỷ lệ thông thường là 3% cho 3★, 18% cho 2★ và 79% cho 1★.
  Lượt cuối gói 10 luôn từ 2★ trở lên. Hai kiểu quay dùng chung bộ đếm
  `/uma-pity`. Khi đã quay 59 lượt liên tiếp chưa có 3★, lượt kế tiếp chắc chắn
  nhận 3★. Trúng 3★ ở bất kỳ lượt nào, kể cả trùng, đưa bộ đếm về 0.
- **Mảnh**: nhận nhân vật mới thì thêm vào bộ sưu tập. Khi quay trùng, nhận
  1 mảnh cho 1★, 3 mảnh cho 2★ hoặc 10 mảnh cho 3★ theo số sao gốc. Mỗi loại
  mảnh chỉ dùng cho đúng nhân vật đó. Mảnh dư vẫn được giữ khi đã lên 5★.
- **Nâng sao**: mở `/uma-upgrade`, chọn nhân vật rồi bấm nút **Nâng** ghi rõ
  số sao và chi phí. Mỗi lần chỉ lên một cấp. Nâng sao giữ nguyên số dư Carats,
  tỷ lệ quay, bộ đếm bảo đảm và số lần trúng 3★ trong lịch sử.

| Mức nâng | Mảnh cần dùng |
| --- | ---: |
| 1★ → 2★ | 5 |
| 2★ → 3★ | 15 |
| 3★ → 4★ | 30 |
| 4★ → 5★ | 60 |

**Huấn luyện:** trong `/uma-collection-list`, chọn tên, chọn Speed, Stamina,
Power, Guts hoặc Wisdom, rồi bấm **Tập** để xác nhận. Mỗi buổi tốn 100 Carats,
tăng 1–10 điểm cho chỉ số đó. Toàn bộ bộ sưu tập dùng chung một lượt mỗi ngày,
làm mới lúc 00:00 giờ Việt Nam. Lệnh `/uma-train` thực hiện buổi tập ngay.
Nếu bỏ trống `chi_so`, bot chọn chỉ số thấp nhất, ưu tiên theo thứ tự trên nếu
bằng nhau. `/uma-stats` kèm `ten_nhan_vat` mở lại thẻ để kiểm tra kết quả.

**Hồ sơ cũ:** lần sử dụng đầu tiên, bot chia đều điểm từng nhân vật vào 5 chỉ
số, giữ nguyên tổng. Ví dụ 23 điểm thành 5, 5, 5, 4, 4. Lịch sử quay chi tiết
trong SQLite được tính một lần để cấp mảnh và khởi tạo bộ đếm bảo đảm. Chỉ có
tổng lượt quay từ JSON cũ thì hai giá trị này bắt đầu từ 0.

## 43 lệnh bổ sung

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
| 9 | `/uma-stats [ten_nhan_vat]` | Thống kê bộ sưu tập, mảnh, Scout và huấn luyện; có tên thì mở thẻ nhân vật. |
| 10 | `/uma-pulls` | 10 đợt Scout gần nhất từ khi chạy bản Go. |
| 11 | `/uma-compare` | Các nhân vật chung và riêng của hai bộ sưu tập. |
| 12 | `/uma-shop` | Cửa hàng 5 danh hiệu trang trí hồ sơ. |
| 13 | `/uma-buy` | Mua danh hiệu bằng Carats; mỗi danh hiệu mua một lần. |
| 14 | `/uma-inventory` | Xem các danh hiệu đã mua. |
| 15 | `/uma-title` | Trang bị danh hiệu; `none` để bỏ. |
| 16 | `/uma-work` | Nhận ngẫu nhiên 400–800 Carats, mỗi 4 giờ. |
| 17 | `/uma-quests` | Nhiệm vụ daily, Scout 10 lượt, trả lời đúng, làm việc; reset theo UTC+7. |
| 18 | `/uma-claim` | Nhận thưởng nhiệm vụ, mỗi nhiệm vụ một lần/ngày. |
| 19 | `/uma-train ten_nhan_vat [chi_so]` | Tập ngay với 100 Carats, tăng 1–10 điểm cho một chỉ số; một lần/người/ngày. |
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
| 30 | `/bot-health` | Thời gian chạy, độ trễ, bộ nhớ, lượt Gemini, tình trạng sao lưu và xử lý lệnh. |
| 31 | `/uma-home` | Bảng riêng tư với ví, bộ sưu tập, mục tiêu; điểm danh, làm việc và nhận thưởng ngay bằng nút. Nút chưa sẵn sàng bị vô hiệu hóa. |
| 32 | `/uma-help` | Menu trợ giúp theo nhóm, 8 lệnh/trang; nhóm quản trị kiểm tra quyền hiện tại. |
| 33 | `/uma-search tu_khoa` | Tìm một phần tên tiếng Anh trong pool hiện tại, kèm độ hiếm và tình trạng sở hữu. Từ khóa 1–60 ký tự. |
| 34 | `/uma-collection-list [bo_loc]` | 8 nhân vật/trang; lọc theo 1–5★ hiện tại, yêu thích, có mảnh hoặc đủ mảnh. Chọn tên để tập và nâng sao. |
| 35 | `/uma-cooldowns` | Thời điểm điểm danh, làm việc, huấn luyện tiếp theo; ngày mới lúc 00:00 UTC+7. |
| 36 | `/uma-claim-all` | Nhận mọi thưởng nhiệm vụ đủ điều kiện trong một transaction, có từng dòng lịch sử; không trả thưởng hai lần khi bấm đồng thời. |
| 37 | `/uma-goal [carats]` | Đặt/xem mục tiêu tiết kiệm, 0 để bỏ; tối đa 9.000.000.000.000 Carats. Lưu qua restart, không trừ hoặc khóa số dư. |
| 38 | `/remind-edit ma [phut] [noi_dung]` | Sửa nhắc đang chờ của chính bạn; thời gian mới tính từ bây giờ, cùng giới hạn với `/remind`. Cần ít nhất một thay đổi; từ chối khi đến hạn/đang gửi. |
| 39 | `/poll-close ma` | Người tạo hoặc quản trị viên đóng poll trước hạn trong đúng kênh/server, giữ kết quả và gỡ các nút bỏ phiếu. |
| 40 | `/poll-retract ma` | Rút phiếu của chính bạn khỏi poll còn mở trong đúng kênh/server; có thể bỏ phiếu lại. |
| 41 | `/uma-pity` | Số lượt Scout còn lại trước khi chắc chắn có 3★ và cách tính. |
| 42 | `/uma-shards [ten_nhan_vat]` | Lọc nhân vật có mảnh hoặc xem tiến độ của một nhân vật đã sở hữu. |
| 43 | `/uma-upgrade [ten_nhan_vat]` | Lọc nhân vật đủ mảnh hoặc xem trước chi phí của một nhân vật. Bấm nút để nâng sao. |

## Tương tác mới

- Các lệnh 31–43 trả phản hồi riêng tư. Poll vẫn cập nhật kết quả công khai tại
  tin gốc khi bỏ phiếu, đổi phiếu, rút phiếu hoặc đóng poll.
- Bảng cá nhân, trợ giúp và danh sách được cập nhật ngay trên cùng message;
  nút/menu có kiểm tra chủ sở hữu và hết hạn sau 15 phút. Mở lại lệnh để tiếp tục.
- Menu và nút giữ giao diện gốc của Discord; bot không điều khiển animation,
  font hoặc bố cục của ứng dụng Discord. Xem [quy ước thiết kế](../DESIGN.md).

## Quy tắc

- Carats là tiền ảo trong bot, không quy đổi tiền thật.
- Thưởng nhiệm vụ: daily 200, Scout 300, quiz/đoán ảnh 200, work 150 Carats.
- Điểm huấn luyện phục vụ bảng xếp hạng; không thay đổi xác suất Scout hoặc đua.
- Dữ liệu JSON từ Python không có lịch sử giao dịch/Scout chi tiết hay lịch sử chuỗi điểm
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
