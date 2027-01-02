# Vận hành UmaGP Go

## Cấu hình và quyền

Copy `.env.example` thành `.env`; không commit token. Biến môi trường bên ngoài
được ưu tiên hơn `.env`. Các biến đã có ở Python tiếp tục được hỗ trợ.

| Biến | Mặc định / ý nghĩa |
| --- | --- |
| `DISCORD_TOKEN` | Bắt buộc khi kết nối Discord. |
| `GEMINI_API_KEY` | Dùng cho hỏi đáp, quiz và biên tập tin. Thiếu key vẫn dùng được kinh tế, poll, nhắc việc và dịch dự phòng. |
| `GEMINI_MODEL` | `gemini-3.5-flash-lite`; tên model phải có quyền truy cập từ tài khoản của bạn. |
| `GUILD_ID` | Server đăng ký slash command; để trống sẽ đăng ký toàn cục. Khuyến nghị cấu hình server riêng. |
| `NEWS_CHANNEL_ID`, `PING_ROLE_ID` | Kênh tin và role ping; cài đặt trong SQLite ghi đè các giá trị này. |
| `DB_PATH` | `data/umagp.db`. |
| `HEALTH_ADDR` | `127.0.0.1:8080`; rỗng để tắt HTTP health endpoint. |
| `POLL_MINUTES` | 10; hợp lệ 1–1.440. |
| `MAX_POSTS_PER_CYCLE` | 3; hợp lệ 1–20. |
| `IMAGE_WORKERS`, `AI_WORKERS` | 2 mỗi loại; hợp lệ 1–16. |
| `AI_USER_HOURLY_LIMIT` | 20 lượt Gemini mỗi người trong 1 giờ kể từ lượt đầu. 0 tắt giới hạn riêng; tối đa 1.000. |
| `BACKUP_KEEP` | Giữ 7 bản SQLite tự động trên ổ lưu dữ liệu; 0 tắt, tối đa 30. |
| `X_ENG_RSS_URL`, `X_JP_RSS_URL`, `FB_RSS_URL` | RSS tùy chỉnh; để trống dùng nguồn dự phòng. |
| `FALLBACK_BANNER` | Ảnh Steam mặc định giống bot Python. |

`IMAGE_WORKERS` cũng giới hạn toàn bộ tác vụ Scout/collection/đoán ảnh, gồm giai
đoạn tải portrait. Nếu đã đủ tác vụ, bot báo bận trước khi trừ Carats Scout.
Giới hạn này tránh nhiều yêu cầu cùng giữ ảnh tải về trong khi chờ dựng PNG.

Mời bot với scope `bot applications.commands`. Cấp theo các chức năng cần dùng:

- View Channels, Send Messages, Embed Links, Attach Files, Read Message History.
- Create Public Threads, Send Messages in Threads nếu bật auto-thread.
- Manage Messages cho xóa tin; Manage Channels và Manage Roles cho quyền kênh;
  Moderate Members cho timeout. Role bot phải đủ cao theo quy định Discord.
- Không cần Message Content Intent hay Server Members Intent. Mã Go dùng
  Guilds Intent và interaction.

Slash command quản trị có default permission Administrator và được kiểm tra
lại khi xử lý. Modal thông báo cũng kiểm tra quyền tại thời điểm submit.
Allowed mentions mặc định tắt; chỉ role được cấu hình rõ ràng mới được ping.

## Triển khai bằng Docker Compose

Host chỉ có egg Node.js có thể dùng `index.js` để chạy binary Go. Xem
[hướng dẫn Meowlix/Pterodactyl](PTERODACTYL.md) cho install qua Git, chế độ
kiểm tra mặc định và cấu hình live giới hạn trong server thử nghiệm.

```sh
cp .env.example .env
# Điền thông tin kết nối trong .env.
docker compose build
```

`Dockerfile` mặc định `VERSION=dev`, nên image build bằng lệnh trên sẽ in
`version=dev` trong log và trong kết quả `--check`. Để khớp phiên bản đang phát
hành (ví dụ `2.2.1`), truyền build arg đúng phiên bản đang triển khai, ví dụ
`docker compose build --build-arg VERSION=2.2.1`.

Nếu chuyển dữ liệu, dừng bot cũ rồi import vào volume **trước** khi bật dịch vụ:

```sh
docker compose run --rm -v "$PWD:/legacy:ro" bot --import-legacy /legacy
docker compose up -d
docker compose logs --tail=100 bot
```

Cài mới không cần bước import. Volume `bot-data` lưu database; không xóa volume
khi nâng cấp. Container chạy non-root, root filesystem read-only và tắt Linux
capabilities. Cấu hình tham khảo dùng 512 MiB/2 CPU và `GOMEMLIMIT=384MiB`
cho Go; cần đo lại theo tải thật. GOMEMLIMIT là giới hạn mềm của runtime.

Image và Compose đã được cung cấp; máy phát triển hiện tại không có Docker để
xác minh build/chạy container. Linux executable được build chéo từ Go.

## Linux systemd

Mẫu `deploy/umagpbot.service` giả định:

- User/group hệ thống `umagpbot` đã được tạo.
- Binary ở `/opt/umagpbot/umagpbot`, cấu hình ở `/opt/umagpbot/.env`, chỉ owner
  hoặc root đọc được token.
- systemd quản lý `/var/lib/umagpbot` bằng `StateDirectory`.
- File unit được cài vào `/etc/systemd/system/umagpbot.service`.

Trước khi bật service, import bằng cùng user vào
`/var/lib/umagpbot/umagp.db` nếu cần. Sau đó dùng `systemctl daemon-reload` và
`systemctl enable --now umagpbot`. Chỉ bật một instance; không nhân replica.

## Kiểm tra sức khỏe

`GET /healthz` và `/readyz` trả 200 khi Gateway đã Ready và SQLite ping thành
công; trả 503 khi mất kết nối. Endpoint không trả token hoặc hồ sơ người dùng.
`--check` là kiểm tra offline và có thể tạo database trống ở đường dẫn đã chọn.

`/bot-health` trả riêng cho người gọi: uptime, độ trễ, RAM heap, bộ đếm lệnh,
trạng thái sao lưu và lượt Gemini. Trên Linux, RAM RSS và CPU chỉ tính tiến trình
Go, không bao gồm Node hay cả container. CPU dùng hai mẫu cách nhau khoảng một
phút (100% = một lõi); mẫu đầu chưa có tỷ lệ. Console ghi cảnh báo vận hành.
Để nhận thêm cảnh báo trong Discord, quản trị viên dùng `/admin-log kenh:#...`
với một kênh riêng có quyền gửi và nhúng link. Bỏ trống `kenh` để tắt. Bot gộp
cảnh báo và giới hạn từng loại một lần/giờ, không ping. Khi Discord bị gián đoạn,
hãy xem Console.

### Giới hạn Gemini

- Giới hạn riêng áp dụng chung cho các lệnh và nút bấm gọi Gemini. Lượt được
  tính lúc bắt đầu yêu cầu mới, kể cả khi nhà cung cấp từ chối. Thử lại HTTP
  502/503 trong một lượt không trừ thêm. Tác vụ chạy theo lịch không trừ lượt cá nhân.
- Câu trả lời văn bản tối đa 8 KiB được dùng lại 15 phút cho cùng đầu vào và
  model. Câu hỏi, hướng dẫn build, kỹ năng và dịch riêng theo người gọi. Hồ sơ
  nhân vật, tóm tắt và giải thích cùng một bản tin có thể dùng chung. Tối đa 128
  mục trong RAM, dọn mục hết hạn mỗi phút, không lưu câu hỏi vào SQLite. Không
  dùng lại quiz hoặc bản biên tập JSON.
- HTTP 429 tạm dừng Gemini theo `Retry-After`. Nếu thiếu, bot chờ 1, 2, 4, 8,
  rồi tối đa 15 phút khi bị từ chối liên tiếp. Tin dùng dịch dự phòng ngay khi
  biên tập thất bại. Bộ đếm của bot, khoảng nghỉ và cache được đặt lại khi restart;
  hạn mức thực tế của Google phụ thuộc dự án và vẫn áp dụng sau khi restart.

### Tra cứu Internet với Gemini Free Tier

- Giữ nguyên model và khóa Gemini hiện có. Tính năng này dùng nguồn công khai
  [Mwmbl](https://developer.mwmbl.org/), Wikipedia Việt/Anh và Umapyoi. Không
  bật thanh toán hoặc gọi công cụ Google Search Grounding. [URL Context](https://ai.google.dev/gemini-api/docs/generate-content/url-context)
  do Gemini thực hiện, có thể dùng bản đã lập chỉ mục và phụ thuộc vào quyền truy
  cập của model cũng như trang đích. Bot không tự tải URL người dùng nhập hay đi
  theo các liên kết kết quả. Xem [bảng giá của Gemini 3.5 Flash-Lite](https://ai.google.dev/gemini-api/docs/models/gemini-3.5-flash-lite#pricing).
- `/ask-web` và phần tra tin mới của `/ask` dùng lượt Gemini như bình thường,
  luôn tra mới, không dùng lại câu trả lời đã lưu. `/web-search` không gọi AI.
  Khi tìm web, bot có thể dùng lại nguồn trong 60 giây, tối đa 64 truy vấn
  trong RAM, giữ nguyên giờ lấy dữ liệu. Tin Global/JP luôn truy vấn lại.
- Tối đa 3 lượt tìm đồng thời, 10 giây mỗi lượt, tối đa 2 MiB mỗi nguồn.
  Sau khi nhận nguồn, bot dành tối đa 45 giây cho Gemini, gồm cả lần thử lại.
  Mỗi người chờ 10 giây giữa hai `/web-search`. `/ask-web` dùng chung thời gian
  chờ và hạn mức với lệnh AI. [Gói ẩn danh Mwmbl](https://developer.mwmbl.org/#pricing)
  giới hạn 1 yêu cầu/giây và 1.000 yêu cầu/tháng theo IP tại thời điểm phát hành.
  Host có thể dùng chung IP với người khác. Nếu một nguồn lỗi, bot vẫn dùng nguồn còn lại và
  ghi tên nguồn lỗi. `/bot-health` đếm riêng số phản hồi có trích dẫn, đọc link
  và trả nguồn dự phòng đã gửi được từ lần khởi động gần nhất. Lần gửi thành
  công đầu tiên của từng chế độ Gemini có xác nhận trong Console, không kèm tên
  người hỏi, câu hỏi, câu trả lời hay URL.
- Khi kiểm tra trên host, dùng `/web-search tu_khoa:Umamusume` trước. Sau đó
  thử `/ask-web cau_hoi:Banner JP nào đang mở?`. Đối chiếu kết quả với nguồn
  và ngày đăng. Nếu hết quota, vẫn có thể mở nguồn trực tiếp.

## Nâng cấp lên v2.2.0

1. Dừng bot, sao lưu toàn bộ thư mục chứa SQLite, gồm cả các file `-wal`, `-shm`
   nếu còn. Cất bản sao riêng ngoài thư mục xoay vòng của bot. Giữ nguyên `.env`
   và đường dẫn `DB_PATH`. Không chạy `--import-legacy` trên database đang dùng.
2. Chạy một bản v2.2.0. Xem `UmaGP SQLite state` để kiểm tra số hồ sơ, trạng thái
   kênh tin, ping, thread và lịch gửi. Dòng này chỉ báo số lượng và tùy chọn,
   không in ID. Nếu số hồ sơ thành 0 ngoài dự kiến, dừng và kiểm tra `DB_PATH`.
3. Kiểm tra `UmaGP ready commands=88 new_features=48 version=2.2.0` và
   `UmaGP SQLite snapshot verified` nếu đã bật sao lưu. Xem `/uma-home`,
   `/uma-pity`, `/uma-shards`, `/uma-upgrade` và `/news-settings` trong Discord.
    Chỉ mở bảng sẽ không tiêu Carats hoặc mảnh.

Khi nâng lên v2.2.0, bot thêm `teams` và `league_matches` trong SQLite khi mở database.
Không nhập lại JSON, không phải đổi biến môi trường. Đội hình dùng chung theo
tài khoản; trận và điểm tách theo server. Bảng xếp hạng tuần lấy từ lịch sử trận,
không cần chạy tác vụ xóa điểm. Nếu bản sao tự động của hôm nay đã có, bot
kiểm tra lại file đó, không thay thế nó bằng trạng thái mới trong cùng ngày.

Lần đầu đọc hồ sơ v2.0.x, bot xét các đợt Scout theo thứ tự ghi trong bảng
`pulls`. Mảnh chỉ cấp cho lượt trùng có `is_new=false` và tên đã sở hữu.
Lịch sử thiếu thông tin trùng vẫn có thể cho biết sao của lượt quay. Đợt lỗi
hoặc lượt không xác định ngắt chuỗi bảo đảm. Chuỗi cũ dài từ 59 lượt được
giới hạn ở 59 để lượt tiếp theo bảo đảm 3★. Các tổng cũ giữ nguyên. Bot chia
điểm huấn luyện từng nhân vật vào 5 chỉ số và ghi `progression.version=1` cùng
tiến độ trong một giao dịch, không phát lại khoản thu/chi hay sửa lịch sử.
Nếu giao dịch thất bại, bot sẽ thử lại khi đọc hồ sơ lần sau.

Khi cần quay lại v2.0.x, dừng bot và cất thêm bản sao trạng thái mới. Bản cũ
có thể bỏ mất tiến độ khi ghi hồ sơ v2.1.0. Dùng bản sao tương ứng trước nâng
cấp và đối soát riêng các giao dịch phát sinh sau thời điểm sao lưu. Không ghép
file WAL/SHM của database hiện tại với snapshot được khôi phục.

## Backup và khôi phục

Trong chế độ live, lúc khởi động và sau khi sang ngày mới theo UTC+7, bot tạo
một bản cho ngày đó trong `<DB_PATH>.backups/umagp-YYYY-MM-DD.db`. Bot dùng
kết nối riêng đọc SQLite gồm cả WAL, kiểm tra `PRAGMA quick_check` và các bảng
chính, sau đó công bố file bằng hard link cùng ổ. Thư mục riêng yêu cầu quyền
ghi và hỗ trợ hard link. File đã có trong ngày được kiểm tra lại khi khởi động.
Chỉ file đúng mẫu ngày trong thư mục này được xoay vòng sau khi kiểm tra thành
công. Không đặt bản sao thủ công trong thư mục tự động. Nếu gặp lỗi, xem
`/bot-health` và Console; bot thử lại sau 15 phút. `--check` không chạy lịch.

Các file này nằm cùng ổ với database. Tải thêm một bản về nơi riêng, đặc biệt
trước khi đổi host, cập nhật lớn hoặc xóa server. Dữ liệu không được tự gửi lên
GitHub hay một dịch vụ khác. Lệnh sao lưu thủ công:

```sh
./dist/umagpbot --db data/umagp.db --backup backups/umagp-2026-12-29.db
```

Tạo thư mục `backups` trước; đích phải chưa tồn tại. CLI dùng SQLite
`VACUUM INTO` để có snapshot nhất quán, gồm dữ liệu đã nằm trong WAL.
`/admin-backup` gửi snapshot qua DM hoặc phản hồi riêng tư, giới hạn 8 MiB.
Backup chứa hồ sơ và nhắc việc riêng: mã hóa và giới hạn truy cập khi lưu trữ.

Khôi phục khi bot đã dừng: giữ bản sao database hiện tại cùng các file WAL/SHM,
đưa snapshot về `DB_PATH`, bảo đảm quyền sở hữu đúng rồi bật lại. Giữ nguyên
các JSON cũ để quay về trạng thái trước chuyển đổi. Nếu quay lại Python sau
khi Go đã nhận giao dịch mới, cần xử lý riêng phần dữ liệu phát sinh.

## Khi tiến trình hoặc mạng gián đoạn

- Số dư và thưởng được commit trong transaction; khóa interaction chống xử lý
  lặp. Quiz/đoán ảnh có một người thắng; giao dịch thua cuộc được rollback.
- Cược đua, vị trí đường đua, phiếu bầu, người tham gia Giveaway và nhắc việc
  được lưu trong SQLite. Các phiên đến hạn tiếp tục xử lý khi bot Ready lại.
- Tin tức được ghi trạng thái `sending` trước khi gửi Discord. Nếu lỗi/crash
  khiến kết quả gửi chưa rõ, trạng thái được giữ để tránh tự đăng lại. Tin đó
  có thể chưa xuất hiện trên Discord. `/news-status` báo số tin cần đối soát.
- Đối soát bằng message trong kênh và bản ghi `news` trong SQLite. Chỉ reset
  một tin để thử gửi lại khi đã xác nhận lần gửi trước không thành công. Giữ
  snapshot trước mọi chỉnh sửa database.
- `/news-status` ghi giờ ngay cả lần quét khởi tạo và kết quả tổng hợp/sinh nhật
  gần nhất. Digest thử chuẩn bị tối đa một lần trong từng khoảng 10 phút của
  giờ đã chọn. Bot đặt khóa trước khi đăng, kể cả với digest và sinh nhật.
  Khi đăng tin gặp HTTP 429/502, bot không gửi lại tự động. Một lần gửi lỗi có thể
  bỏ lỡ thông báo của ngày đó; khóa được giữ để tránh gửi lặp. Khi thấy “Chờ
  đối soát”, kiểm tra kênh thực tế trước khi đăng thủ công.
- Nhắc việc lỗi gửi DM được thử lại tối đa 3 lần, cách nhau một phút. Crash sau
  khi Discord nhận DM và trước khi ghi kết quả có thể tạo một DM lặp sau restart.
  Bot không đưa nội dung nhắc riêng vào kênh công khai.
- Khi sửa thời gian nhắc, worker kiểm tra lại deadline trong transaction trước
  khi gửi; dữ liệu đã đọc trước đó không làm nhắc mới bị gửi sớm.
- Callback và sửa phản hồi interaction dùng 64 bucket mỗi loại, không giữ URL
  token làm khóa cache. Các token trùng shard có thể phải chờ chung giới hạn;
  chờ này quan sát context. Khi Discord trả HTTP 429, bot đọc `Retry-After`,
  `retry_after` và `X-RateLimit-Reset-After`, lấy thời gian dài nhất. Bot chỉ
  gửi lại đúng nội dung HTTP một lần nếu chờ tối đa 2 giây và còn ít nhất
  250 ms trong ngân sách phản hồi. Bot không chạy lại lệnh hay giao dịch.
  Phản hồi 429 toàn cục hoặc không phải JSON tạm dừng các interaction khác;
  nếu thiếu thời gian chờ hợp lệ, bot bỏ lần gửi lại và tạm nghỉ 60 giây
  trong bộ nhớ cho phạm vi bị giới hạn. Gửi tin qua kênh/DM
  và các API thông thường giữ chính sách retry 429 của Discord session; nhắc
  việc tiếp tục dùng lịch thử lại ở trên khi gửi thất bại. Chờ rate-limit trong
  các lời gọi thông thường này vẫn có thể kéo dài sau khi context bị hủy.
- Gửi Discord và commit SQLite là hai hệ thống riêng. Không có bảo đảm gửi qua
  mạng đúng một lần cho mọi tình huống. Lịch sử ví và dữ liệu phiên là nơi kiểm
  tra kết quả nếu việc sửa message thất bại.

## Bảo mật dữ liệu

`.env`, `data/`, `dist/`, database và cache được bỏ qua trong Git. `.dockerignore`
chỉ đưa mã Go và module vào build context, không đưa các JSON có hồ sơ cũ.
Repo gốc đã có `user_data.json` trong lịch sử Git; việc bỏ qua file mới không
xóa dữ liệu trong lịch sử cũ. Cân nhắc xử lý riêng nếu đó là dữ liệu thực tế.

Hồ sơ và quyền quản trị tiếp tục dùng chung toàn bot như Python. Khi chưa có
thiết kế phân tách nhiều server, chỉ cấp bot cho server đáng tin cậy và cấu hình
`GUILD_ID`. Phản hồi AI, website và RSS được xử lý như dữ liệu bên ngoài; cần
xem xét tính đúng đắn trước khi dùng làm thông báo chính thức.
