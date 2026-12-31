# Deploy qua Git trên Meowlix / Pterodactyl

## Phạm vi

Bot chạy bằng binary Go Linux amd64. `index.js` là bộ khởi chạy cho egg
`node.js generic`, dùng Node.js 22 trở lên; panel đang dùng Node.js 25.
Không cần thêm npm package hoặc cài Go trên host.

Launcher đọc phiên bản và SHA-256 đã ghim trong `deploy/release.json`, tải đúng
asset từ GitHub Releases qua HTTPS và kiểm tra checksum trước khi chạy. Cache
được lưu ở `.runtime/<tag>/` và kiểm tra lại ở mỗi lần khởi động. File tải dở
hoặc sai checksum không được chạy. Các redirect chỉ tới những host tải asset
GitHub được cho phép; download có timeout 120 giây và giới hạn 64 MiB.
Mỗi container chạy một launcher. Lần khởi động sau dọn file tải dở có tên do
launcher tạo khi tiến trình cũ đã dừng, kể cả khi container tái sử dụng PID.

Bản đầu hỗ trợ Linux x64. Host khác kiến trúc sẽ nhận thông báo lỗi trước khi
tải file. Bộ nhớ Go mặc định `512MiB`, `GOMAXPROCS=2`, một worker ảnh và một
worker AI. `GOMEMLIMIT` là giới hạn mềm; RAM Node và các phần ngoài Go vẫn tính
vào quota 1 GB của panel.

## Thiết lập Startup

| Mục | Giá trị |
| --- | --- |
| Docker image | Nodejs 25 |
| Git Repo Address | `https://github.com/wiothemilo-lang/Umagpbot.git` |
| Install Branch | `main` |
| User Uploaded Files | Disabled (0) |
| Auto Update | Disabled (0); bật cho một lần Start khi chủ động cập nhật |
| Main file | `index.js` |
| Git Username / Git Access Token | Để trống cho repo public |
| Additional / Uninstall Node packages | Để trống |
| Additional Arguments | Để trống |

Lưu từng mục đã đổi. Với egg này, URL repo và branch được dùng trong bước
**install**. Việc Save hoặc Start không tự clone repo vào một thư mục trống.

### Cài mới khi thư mục server trống

1. Xác nhận tab Files không có dữ liệu cần giữ. Kiểm tra đã có bản phát hành
   được ghi trong `deploy/release.json` trên GitHub Releases.
2. Chạy Install/Reinstall của panel để egg clone repo. Reinstall có thể xóa
   file trên host: chỉ dùng sau khi đã xác nhận thư mục trống, hoặc có backup
   được tải về và cho phép thực hiện việc cài lại.
3. Chờ cài đặt xong. Kiểm tra thư mục gốc có `index.js` và `deploy/`.
4. Bấm Start, xem Console. Lần đầu launcher tạo `.env` từ mẫu nếu file này chưa
   tồn tại, tải binary, kiểm tra checksum và chạy chế độ `check`.

Repo có hai JSON cũ phục vụ migration; launcher không import chúng. Cài thử
dùng database mới, không thay đổi các file nguồn đó.

### Repo đã được clone

Không cần cài lại để chạy. Nếu `index.js` chưa có, cần cập nhật checkout tới
commit đã thêm launcher, giữ nguyên `.env`, `data/` và các file đang dùng.
`Auto Update=0` giữ mã hiện tại qua mỗi lần restart. Khi chủ động nâng cấp, dừng
bot, backup dữ liệu rồi pull bản đã kiểm thử; launcher sẽ dùng asset tương ứng
manifest của commit mới. Không dùng `git reset --hard` để xử lý thay đổi chưa rõ.

**Cập nhật từ v2.0.2 hoặc v2.0.3 lên v2.1.0:**

1. Kiểm tra GitHub Releases đã có `v2.1.0` và binary Linux. Dùng **Stop**,
   chờ tiến trình dừng rồi nén đúng thư mục `data/` trong **Files**. Để bản nén
   ngoài `data/` và tải về nơi riêng. Giữ các bản cũ, `.env`, JSON và cache.
2. Trong **Startup**, bật **Auto Update**. Giữ `main`, `index.js`, Node.js 25
   và **User Uploaded Files** tắt. Mở **Console**, bấm **Start** một lần.
   Khi Git đã cập nhật, trả **Auto Update** về **Disabled**. Không cần restart
   để lưu tùy chọn này. Nếu Git báo xung đột, giữ dữ liệu và kiểm tra trước khi tiếp tục.
3. Xác nhận `mode=live`, `UmaGP SQLite state`, `UmaGP ready commands=83
   new_features=43 version=2.1.0` và `UmaGP SQLite snapshot verified`. Lịch tin
   lấy theo cấu hình SQLite hiện có. Dùng `/uma-home` và `/bot-health` để kiểm tra.
   Xem [nâng cấp hồ sơ và khôi phục](OPERATIONS.md#nâng-cấp-từ-v20x-lên-v210).

## Chạy kiểm tra trước

Mẫu `.env` đặt `UMAGP_MODE=check`. Trong chế độ này:

- Cần mạng tới GitHub nếu chưa có binary đúng checksum trong cache.
- Không đăng nhập Discord/Gemini, không đăng ký hoặc sửa slash command.
- Chạy `--check` với database riêng `data/preflight.db`.
- Thành công in registry 83 lệnh, 43 tính năng bổ sung và `UMAGP_CHECK_OK`.
- Tiến trình thoát với mã 0; panel trở về Offline là kết quả bình thường.
  Nếu panel tự khởi động lại tiến trình kiểm tra, dùng Stop.

Kết quả này xác nhận launcher, quyền thực thi binary và SQLite trên host.
Gateway, quyền Discord, nguồn tin ngoài và dựng ảnh dưới tải vẫn cần kiểm tra
riêng khi bật live.

## Kết nối Discord thử nghiệm

1. Dùng bot và server Discord thử nghiệm. Dừng instance cũ nếu dùng cùng token.
2. Mở `.env` trong Files; tự điền `DISCORD_TOKEN` và `GUILD_ID`. Giữ token ngoài
   Git, chat, ảnh chụp và log. Thay `UMAGP_MODE=check` thành `UMAGP_MODE=live`.
3. Giữ `DB_PATH=data/umagp-trial.db` cho lần thử mới. Launcher không ghi đè `.env`
   hiện có và từ chối live khi thiếu token hoặc ID server hợp lệ. Biến môi trường
   do panel đặt được ưu tiên hơn `.env`.
4. Mời bot với scope `bot applications.commands`, quyền xem/gửi tin, Embed Links,
   Attach Files và Read Message History. Cấp quyền quản trị theo chức năng thực
   sự cần thử; bot không cần privileged intents.
5. Save `.env`, Start rồi chờ `UmaGP ready`. Bot thay toàn bộ slash command trong
   server đã cấu hình. Thử `/bot-health`, `/uma-home`, `/daily`, `/uma-help`,
   `/uma-collection-list`; theo dõi Memory/CPU trong panel.

`GEMINI_API_KEY` là tùy chọn cho nhóm lệnh cần AI. Chưa cấu hình kênh tin thì
không tự đăng tin vào kênh. Dùng Stop để dừng; launcher chuyển tiếp SIGTERM và
SIGINT, chờ Go xử lý kết thúc.

### Bot online nhưng Discord báo ứng dụng không phản hồi

`UmaGP ready` xác nhận Gateway và đăng ký lệnh. Sau khi một lệnh trả kết quả
thành công, Console ghi `UmaGP first Discord reply delivered` một lần. Nếu
`/uma-home` hết thời gian, xem dòng `Discord interaction rate limited`:

- `phase=callback` là lần xác nhận đầu tiên. Discord cần nhận nó trong 3 giây.
  Nếu bị từ chối, bot chưa thực hiện giao dịch của lệnh.
- `phase=edit` là lúc gửi kết quả sau khi đã xác nhận. Kiểm tra `/uma-history`
  trước khi lặp lại giao dịch vì thay đổi có thể đã được lưu.
- `retry_after` là thời gian chờ; `paused_until_vn` ghi mốc giờ Việt Nam.
  Nếu `retry_after=unknown`, bot tự nghỉ một phút trong phạm vi bị ảnh hưởng.
  Đây là thời gian nghỉ của bot, Discord có thể giới hạn lâu hơn.
- Khi `source=cloudflare_1015`, ngừng thử cho đến hết thời gian chờ. Nếu lỗi
  lặp lại sau đó, liên hệ hỗ trợ hosting để kiểm tra giới hạn IP đi ra Discord.
  Có thể cung cấp mã lỗi, giờ, `phase` và `retry_after`. Không gửi `.env`, token,
  URL chứa token hay dữ liệu người dùng. Tránh restart liên tục hoặc Reinstall.

Xem [giới hạn của Discord](https://docs.discord.com/developers/topics/rate-limits)
và [thời hạn phản hồi](https://docs.discord.com/developers/interactions/receiving-and-responding).

## Dữ liệu và kiểm thử

- Giữ `data/` qua restart/nâng cấp, không upload đè database đang mở.
- Từ v2.0.3, mặc định bot live tự lưu và kiểm tra tối đa 7 bản theo ngày trong
  `data/umagp-trial.db.backups/` nếu sử dụng DB_PATH ban đầu. Kiểm tra dòng
  `UmaGP SQLite snapshot verified` và `/bot-health`. Thuộc tính mới có mặc định
  sẵn, không cần chép đè `.env`. Xem [sao lưu và Gemini](OPERATIONS.md).
- Sao lưu bằng cơ chế SQLite snapshot của bot rồi download về máy riêng.
  Reinstall và nút xóa server cần được xem là thao tác có thể làm mất dữ liệu.
- Thời hạn gia hạn, điều khoản và việc lưu trữ bền vững do nhà cung cấp quyết
  định. Phải xác nhận các điều này trước khi dùng dữ liệu thật.
- Không cần đưa token Discord vào Git Access Token của panel.

Kiểm tra launcher không cần npm install:

```sh
node --check index.js
node --test tools/pterodactyl.test.cjs
```

Workflow `Node launcher` kiểm tra Node.js 22/25, build Linux bằng Go 1.27.5,
đối chiếu checksum trong manifest và chạy binary thật qua launcher với SQLite
tạm. Lần chạy cache không cần download. Các test download dùng HTTP response
giả lập; việc tải asset từ GitHub thật cần kiểm tra sau khi xuất bản release.

Khi phát hành mới, build Go với `CGO_ENABLED=0`, `GOOS=linux`, `GOARCH=amd64`,
`-trimpath -buildvcs=false -ldflags="-s -w -X main.version=<version>"`. Cập nhật
manifest bằng checksum của artifact đã kiểm thử và tạo release đúng tag/asset.
Không thay nội dung asset của một phiên bản đã phát hành. Checksum trong Git
giúp kiểm tra tính toàn vẹn của asset; mức tin cậy còn phụ thuộc repo và release.
