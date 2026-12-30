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

## Backup và khôi phục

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
- Digest/sinh nhật cũng đặt khóa trước khi gửi. Một lần gửi lỗi có thể bỏ lỡ
  thông báo của ngày đó; khóa được giữ để tránh gửi lặp.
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
