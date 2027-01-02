# UmaGP Bot — Go

[![CI](https://github.com/wiothemilo-lang/Umagpbot/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/wiothemilo-lang/Umagpbot/actions/workflows/ci.yml)
[![Skylos](https://github.com/wiothemilo-lang/Umagpbot/actions/workflows/skylos.yml/badge.svg?branch=main)](https://github.com/wiothemilo-lang/Umagpbot/actions/workflows/skylos.yml)
[![Go review](https://github.com/wiothemilo-lang/Umagpbot/actions/workflows/reviewdog.yml/badge.svg?branch=main)](https://github.com/wiothemilo-lang/Umagpbot/actions/workflows/reviewdog.yml)
[![Go version](https://img.shields.io/github/go-mod/go-version/wiothemilo-lang/Umagpbot)](go.mod)
[![Last commit](https://img.shields.io/github/last-commit/wiothemilo-lang/Umagpbot)](https://github.com/wiothemilo-lang/Umagpbot/commits/main)
[![Issues](https://img.shields.io/github/issues/wiothemilo-lang/Umagpbot)](https://github.com/wiothemilo-lang/Umagpbot/issues)

Bot Discord cộng đồng Umamusume, viết bằng Go với SQLite: **88 lệnh** gồm 40
lệnh gốc và 48 lệnh bổ sung, 7 nguồn tin, Gemini, tra cứu web và giải đua tuần.

**v2.2.1 · Bắt đầu trong Discord**

Trong ô nhắn tin, gõ `/` rồi chọn lệnh của UmaGP. Chọn từng ô tham số, điền
nội dung và nhấn **Enter**. Hai lệnh tra cứu dưới đây chỉ trả kết quả cho bạn.

1. Gõ `/ask-web`, nhập **Banner JP nào đang mở?** vào `cau_hoi`. Gemini nhận
   dữ liệu vừa tra và trả lời kèm số nguồn. Bấm **Nguồn 1** để đối chiếu **[1]**.
2. Gõ `/web-search`, nhập **Umamusume** vào `tu_khoa` để xem tối đa 5 nguồn
   mà không dùng lượt Gemini. Có thể chọn `nguon` là **Global** hoặc **JP**.
3. Muốn đọc một bài cụ thể? Chọn `/ask-web`, nhập `cau_hoi` và `link` HTTPS
   công khai. Chỉ gửi thông tin công khai. [Cách tra cứu và giới hạn](docs/FEATURES.md#tra-cứu-internet).
4. Dùng `/uma-team` chọn và lưu 3 nhân vật. Khi cả hai có đội, gõ `/uma-pvp`
   trong server và chọn đối thủ. Xem điểm bằng `/uma-league`. Đấu miễn phí.

**Scout và huấn luyện**

1. Gõ `/uma-home` để xem ví và bộ sưu tập riêng của bạn.
2. Mở `/uma-pity` để xem còn tối đa bao nhiêu lượt Scout trước khi nhận 3★.
   Mỗi lượt giá 150 Carats. Nếu 59 lượt liền chưa có 3★, lượt thứ 60 chắc chắn có.
3. Mở `/uma-shards` để xem mảnh nhận từ nhân vật trùng. `/uma-upgrade` lọc
   những nhân vật đủ mảnh. Chọn tên và xem chi phí trước khi bấm **Nâng**.
4. Trong `/uma-collection-list`, chọn nhân vật và chỉ số rồi bấm **Tập**.
   Mỗi tài khoản tập một lần/ngày, giá 100 Carats. [Xem quy tắc](docs/FEATURES.md).

Khi nâng cấp, sao lưu `data/` rồi dùng lại đúng SQLite và `.env` hiện tại.
Bot tự thêm bảng đội hình và kết quả giải, giữ số dư và tổng điểm. Không cần
thêm khóa tìm kiếm. Xem [quy trình cập nhật](docs/OPERATIONS.md#nâng-cấp-lên-v220).

Từ v2.0.3, `/bot-health` hiển thị trạng thái sao lưu hằng ngày và hạn mức
Gemini của bạn. `/news-status` hiển thị kết quả gửi tổng hợp và sinh nhật.
Xem [vận hành và khôi phục](docs/OPERATIONS.md) để kiểm tra bản sao trên host.

Bot và công cụ bảo trì viết bằng Go, nằm trong `cmd/`, `internal/` và
`tools/`. `index.js` là launcher Node.js cho host Pterodactyl dùng binary Go
đã build. Hai JSON cũ được giữ nguyên để chuyển đổi. Bản Python và công cụ
benchmark cũ vẫn có trong [lịch sử Git](https://github.com/wiothemilo-lang/Umagpbot/tree/2935113dddbc3d8b88059e45ed526e8adedce3e5).

## Chạy nhanh

Yêu cầu Go 1.24 trở lên. Môi trường kiểm thử cục bộ dùng Go 1.27.5.

```sh
go build -trimpath -o dist/umagpbot ./cmd/umagpbot
cp .env.example .env
# Điền DISCORD_TOKEN, GEMINI_API_KEY, GUILD_ID và NEWS_CHANNEL_ID trong .env.
./dist/umagpbot --check
./dist/umagpbot
```

Windows:

```powershell
go build -trimpath -o dist/umagpbot.exe ./cmd/umagpbot
Copy-Item .env.example .env
# Chỉnh .env trước khi chạy thật.
.\dist\umagpbot.exe --check
.\dist\umagpbot.exe
```

`--check` kiểm tra offline cấu hình, registry và SQLite; không xác thực token,
quyền Discord hoặc API. Chạy lần đầu với `GUILD_ID` của server thử nghiệm.
Khi khởi động thật, bot thay toàn bộ slash command trong phạm vi đăng ký đó.

### Host Node.js / Meowlix

Chọn egg `node.js generic`, Node.js 25, repo này, branch `main` và Main file
`index.js`. Launcher tải binary Linux x64 theo phiên bản/checksum đã ghim và
mặc định chạy kiểm tra với database riêng, chưa đăng nhập Discord. Hướng dẫn
clone repo, cấu hình `.env`, bật live và giữ dữ liệu ở
[Deploy qua Git trên Pterodactyl](docs/PTERODACTYL.md).

## Chuyển dữ liệu từ Python

Dừng bot Python trước khi chuyển. Sao lưu hai JSON và dùng một đường dẫn SQLite
mới. Import chạy trong một transaction và từ chối database đã có dữ liệu.

```sh
./dist/umagpbot --db data/umagp.db --import-legacy .
go run ./tools/verify-migration --source . --db data/umagp.db
./dist/umagpbot
```

Không chạy đồng thời Python và Go cho cùng bot. Hai bản có cơ chế lưu dữ liệu
khác nhau; các giao dịch mới trên SQLite không tự cập nhật ngược về JSON.

## Tính năng và vận hành

- [Danh sách 48 lệnh bổ sung và 40 lệnh gốc](docs/FEATURES.md)
- [Bản xem trước giao diện tương tác](docs/ui-preview.html) — dữ liệu minh họa offline.
- [Cấu hình, quyền, Docker, systemd, backup và giới hạn](docs/OPERATIONS.md)
- [Deploy qua Git trên Meowlix / Pterodactyl](docs/PTERODACTYL.md)
- [Phạm vi kiểm thử và benchmark](docs/VALIDATION.md)
- [Công cụ Go và reviewer miễn phí](docs/DEVELOPMENT.md)
- [Khảo sát Python ban đầu](REWRITE_PLAN.md)

### Thiết kế

- SQLite WAL, `synchronous=FULL`, transaction cho số dư, thưởng và phiếu bầu;
  index cho bảng xếp hạng; lưu khóa interaction để chống xử lý trùng.
- HTTP client dùng lại kết nối, timeout và giới hạn response; chặn kết nối tới
  IP nội bộ trong các yêu cầu HTTP tải dữ liệu.
- Giới hạn 32 interaction đang xử lý; quota AI và dựng ảnh cấu hình riêng.
- Cache nhân vật, ảnh, thumbnail đã resize, nền và gradient có giới hạn; dùng
  `singleflight` khi tải trùng. Từng thẻ được dựng riêng rồi ghép lên ảnh kết quả.
- Phiên quiz, đoán ảnh, đua, Giveaway, nhắc việc và poll được lưu trong SQLite.
- `/uma-home` gom điểm danh, công việc và thưởng vào bảng riêng tư; menu trợ
  giúp và bộ sưu tập có phân trang, thao tác cập nhật trên cùng message.
- Bucket callback và sửa phản hồi Discord giới hạn ở 128 mục; chờ bucket có
  thể hủy theo context. Buffer nén PNG được tái sử dụng trong giới hạn worker.
- Gemini qua REST API `generateContent`, dùng chung HTTP client và giữ nguyên
  `GEMINI_MODEL`. RSS dùng `gofeed v1`; đây là các lựa chọn triển khai so với
  đề xuất SDK/v2 trong bản khảo sát ban đầu.

### Khác biệt và giới hạn cần biết

- Bố cục ảnh Scout 3–4–3 được giữ; giao diện được vẽ lại bằng Go và chưa đối
  chiếu tương đương pixel với Pillow. Ảnh dùng Be Vietnam Pro Bold
  ([SIL OFL 1.1](internal/render/fonts/OFL.txt), `--font-license`). Chữ Nhật
  trong ảnh có thể thiếu ký tự. Embed Discord vẫn dùng font của Discord.
- Backup chuyển sang SQLite snapshot bằng `VACUUM INTO`. Lịch sử giao dịch,
  nhiệm vụ và huấn luyện bắt đầu từ khi dùng bản Go.
- Đua giữ màn hình đường đua, bước tiến ngẫu nhiên và thưởng x3; tiến trình
  được lưu từng bước để tiếp tục khi bot khởi động lại. Thời điểm cập nhật
  chịu ảnh hưởng của mạng và giới hạn Discord.
- Hồ sơ, ví, bảng xếp hạng và cấu hình quản trị tiếp tục dùng chung toàn bot.
  Nên đặt `GUILD_ID` cho một server đáng tin cậy. Góp ý và poll có kiểm tra server/kênh.
- Dịch dự phòng gửi văn bản tới Google Translate/MyMemory khi Gemini không
  dùng được. AI có thể trả lời sai; chưa có kiểm chứng thực tế cho mọi câu quiz.
- Nguồn X/Facebook và website bên ngoài có thể chặn truy cập hoặc đổi cấu trúc.
  RSS/HTML được kiểm thử bằng fixture; cần kiểm tra thêm khi chạy thật.
- Kiểm thử cục bộ chạy ngoại tuyến. Sau mỗi lần cập nhật, xem `UmaGP ready`
  trên host và kiểm tra phản hồi của `/uma-home` trong Discord.

## Kiểm thử

```sh
go mod verify
go vet ./...
go test ./... -count=1
go test -race ./... -count=1  # Cần môi trường có C compiler cho race detector.
go run ./tools/check-compatibility --binary dist/umagpbot --verify-history
```

CI chạy Linux/Windows và race detector trên Linux. Skylos và reviewdog tự động
review PR miễn phí bằng phân tích tĩnh, không cần API AI hoặc tài khoản Cloud.
Skylos dùng Python riêng trong runner; bot, công cụ Go và CI kiểm thử không cần
Python. Không cần token để chạy unit test. Chỉ dùng một tiến trình/database.
