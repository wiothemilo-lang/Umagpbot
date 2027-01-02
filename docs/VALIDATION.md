# Kiểm thử và hiệu năng

## Phạm vi

Unit test chạy offline với SQLite tạm, HTTP giả lập, ảnh một màu và fixture
HTML/RSS. Không cần token và không gửi tin tới Discord.

Các nhóm kiểm tra gồm:

- Registry có 88 tên lệnh duy nhất, 48 mã tính năng bổ sung, option bắt buộc đúng
  thứ tự và default permission cho quản trị viên.
- Transaction rollback, khóa chống interaction trùng, chặn âm/vượt số dư;
  30 daily đồng thời chỉ một lần nhận; 30 Scout x10 đồng thời không chi quá số dư.
- Xác suất theo ngưỡng, lượt cuối x10 tối thiểu 2★, daily UTC+7, chuyển tiền,
  mua/trang bị danh hiệu, work cooldown, nhiệm vụ, huấn luyện và bookmark.
- Import JSON atomic, không ghi nguồn, từ chối import lại, SQLite snapshot và
  integrity check; công cụ đối chiếu bản sao dữ liệu thật không in hồ sơ/ID.
- Quiz/đoán ảnh chỉ một người thắng, kiểm tra người sở hữu và message/kênh,
  đổi phiếu bầu, kết thúc cuộc đua và Giveaway không trả thưởng hai lần.
- Nhắc việc ghi trạng thái thử lại khi context gửi Discord bị hủy, tránh kẹt
  ở trạng thái đang gửi trong lúc bot vẫn chạy.
- HTTP giới hạn dung lượng, URL mạng nội bộ, quota AI, hủy retry, phản hồi
  model rỗng, cache `singleflight`, sinh nhật và lọc NPC.
- RSS/HTML và ID tin tương thích, Unicode normalization và lọc trùng.
- PNG hợp lệ và kích thước 1/10 Scout, collection, ảnh đoán; cache gradient.
- Bảng cá nhân cập nhật message gốc; kiểm tra người sở hữu, hết hạn, menu, lọc,
  phân trang và mốc 00:00 UTC+7. Lệnh 31–48 đều có kiểm tra đường xử lý.
- 30 yêu cầu nhận mọi thưởng đồng thời chỉ một transaction thành công; overflow
  rollback cả số dư, cờ nhận thưởng và từng dòng ledger. Mục tiêu không chi tiền.
- Sửa nhắc việc kiểm tra chủ sở hữu, trạng thái và deadline; worker không gửi
  nhắc đã được dời lịch từ một snapshot cũ. Poll đóng/rút phiếu kiểm tra kênh,
  server, quyền và trạng thái trước khi ghi.
- Tái hiện bucket tăng tuyến tính trong thư viện Discord; 2.000 callback và
  2.000 multipart edit của đường gọi mới chỉ giữ 128 bucket. Chờ mutex và chờ
  reset rate-limit đều hủy theo context. Cooldown tối đa 4.096 mục, dọn mỗi phút.
- Buffer PNG tái sử dụng không thay đổi byte ảnh và giữ tối đa một buffer/worker.
- Interaction gặp 429 chỉ gửi lại HTTP một lần nếu Discord cho phép và còn
  đủ thời hạn. Kiểm tra 429 dạng văn bản, phạm vi tạm nghỉ và chống phát lại
  giao dịch khi sửa phản hồi. Xem [chính sách gửi tin](OPERATIONS.md).
- ID của menu và nút duy nhất trong cùng message, gồm nút disabled ở trang đầu,
  trang hai và trang cuối; đổi menu đặt lại trang đầu. Kiểm tra cả đường mở từ
  bảng cá nhân và các fixture. Khi database lỗi, bảng vẫn gửi thông báo bằng
  phản hồi không truy vấn database, bỏ nút cũ và hướng dẫn mở lại `/uma-home`.

`tools/check-compatibility` đọc JSON registry từ binary và so với hợp đồng 40
lệnh đã trích từ AST Python gốc trong `internal/validation/legacy_commands.json`.
Hợp đồng ghi commit và SHA-256 của nguồn; `--verify-history` xác minh byte gốc
qua `git show`, không thực thi Python. Unit test cũng so registry Go với hợp đồng.
`tools/verify-migration` mở SQLite read-only và so các trường hồ sơ, seen, likes,
recent, archive và settings; số nguyên lớn được giữ chính xác bằng `json.Number`.

## Chạy lại

```sh
go mod verify
go vet ./...
go test ./... -count=1 -coverprofile=coverage.out
go test -race ./... -count=1
go test ./internal/game -run '^$' -bench SQLiteUpdate10000 -benchmem -count=5
go test ./internal/render -run '^$' -bench Gacha10OneSSR -benchmem -count=5
```

Trên Windows có thể dùng `tools/validate.ps1`, hoặc chỉ định `-Go` nếu Go chưa
nằm trong PATH. Script không cần Python, chạy kiểm thử, build hai nền
tảng, kiểm tra 40 lệnh cũ, import từ bản sao và đối chiếu cả SQLite snapshot.
Các file dữ liệu tạm được xóa khi script kết thúc. Thêm `-Race` khi đã có C
compiler phù hợp. `-Version` ghi đè phiên bản lấy từ `deploy/release.json`.

Benchmark Python ban đầu: `docs/baseline.json`. Benchmark Go cập nhật một hồ sơ
trong SQLite 10.000 hồ sơ, và dựng PNG 10 thẻ có một 3★ với ảnh tổng hợp.
`BenchmarkGacha10OneSSR` giữ thumbnail, nền và gradient đã làm nóng;
`BenchmarkGacha10OneSSRColdPortraits` xóa cache thumbnail mỗi lượt, vẫn giữ nền
và gradient. Cả hai dùng 10 tên nhân vật khác nhau và PNG 512 × 768 một màu,
cùng kích thước fixture Python. Các thuật toán vẽ, nén ảnh và độ bền ghi khác
Python; chỉ số hai bản thể hiện chi phí từng triển khai trên dữ liệu tổng hợp.
Script đo Python đã được bỏ cùng bản bot cũ; mã đo và nguồn gốc vẫn có trong
commit `2935113`. Các benchmark Go trong `internal/game` và `internal/render`
là cách đo tiếp tục được duy trì. Không gán số đo Python cũ cho mã Go mới.

Một lần đo ban đầu phát hiện nhiều thời gian CPU trong mask phủ toàn canvas.
Phần dựng thẻ đã đổi sang bề mặt ảnh nhỏ, viền bo góc rồi ghép lên ảnh kết quả;
nền và thumbnail được cache với giới hạn số lượng/dung lượng. Các buffer trong
cache được đọc bất biến khi dựng đồng thời.

### Kết quả cục bộ ngày 29/12/2026

Windows amd64, Go 1.27.5, Intel Core i5-5200U, GOMAXPROCS=4. Giá trị dưới đây
là trung vị của các kết quả `ns/op` từ benchmark; không phải p50 của yêu cầu
Discord. Dữ liệu thô: [benchmark-go.txt](benchmark-go.txt),
[benchmark-go.json](benchmark-go.json).

| Công việc Go | Trung vị |
| --- | ---: |
| Cập nhật 1 trong 10.000 hồ sơ SQLite, 5 mẫu | 1,505 ms |
| PNG Scout 10 thẻ, 1 thẻ 3★, cache thumbnail nóng, 3 mẫu | 77,452 ms |
| Cùng fixture, cache thumbnail bị xóa mỗi lượt, 3 mẫu | 234,745 ms |

Baseline Python đã ghi trước đó: JSON 10.000 hồ sơ 344,591 ms; ảnh Scout 10
thẻ có một 3★ 369,464 ms. Kiểu lưu trữ, cache và phần vẽ khác nhau; cần kiểm
tra trên tải thật trước khi đưa ra cam kết hiệu năng.

Chưa có đo tải Discord/Gemini, p95/p99 theo lưu lượng thật, RSS tiến trình hoặc
kiểm thử container/VPS. Go heap trong `/bot-health` không đại diện cho toàn bộ
RAM tiến trình. Không suy ra hệ số tăng tốc toàn bot từ các benchmark cục bộ.

Script ghi kết quả thực chạy, coverage, SHA-256 của hai binary và các giới hạn
môi trường vào [validation-results.json](validation-results.json) khi toàn bộ
kiểm tra offline thành công.

## Bổ sung ngày 30/12/2026

### Bộ nhớ và hiệu năng

Kiểm thử `TestLegacyInteractionBucketGrowthReproduction` gọi callback của
discordgo v0.29 qua HTTP giả lập: 512 interaction giữ 512 bucket. Đường gọi
mới dùng 64 shard callback và 64 shard sửa phản hồi; token không nằm trong
khóa được giữ. `TestInteractionBucketsStayBounded` chạy 4.000 yêu cầu giả lập
và xác nhận 128 bucket. Đây là bằng chứng cho cấu trúc bị giữ đã sửa; chưa phải
phép đo RSS/heap toàn tiến trình dưới tải Discord thật.

So sánh bật/tắt buffer PNG trên cùng mã, fixture Scout 10 thẻ nóng, 5 mẫu,
Go 1.27.5/Windows amd64/i5-5200U: [dữ liệu thô](benchmark-polish.txt).

| Cấu hình | Bytes/op điển hình | Allocations/op | Trung vị thời gian |
| --- | ---: | ---: | ---: |
| Tái sử dụng buffer | 5.675.064 | 38.303 | 59,481 ms |
| Tạo buffer mỗi lần | 6.541.502 | 38.328 | 58,347 ms |

Giảm khoảng **13,25% byte cấp phát/lượt**; thời gian ở lần đo này tăng khoảng
1,9%. Không tuyên bố tăng tốc dựng ảnh. Mục tiêu của thay đổi là giảm cấp
phát/áp lực GC với bộ nhớ giữ lại có giới hạn. Đã giảm số chân dung cần tải
cho thẻ bộ sưu tập từ tối đa 12 xuống đúng 6 nhân vật duy nhất hiển thị; chưa
đo độ trễ mạng thật. Index `(owner,kind,state)` hỗ trợ truy vấn giới hạn phiên.

Pool PNG tách tham chiếu canvas và buffer đầu ra sau mỗi lượt để tránh giữ cả
ảnh cuối trong cache; kiểm thử kiểm tra trực tiếp hai tham chiếu này. Các buffer
nén nội bộ được giữ theo giới hạn worker, ảnh đầu ra không thay đổi byte.

### Giao diện offline

Tạo lại fixture và bản xem trước (PowerShell):

```powershell
$env:UMAGP_UI_PREVIEW = Join-Path (Get-Location) 'docs/ui-payloads.json'
go test ./internal/bot -run TestPanelPayloadFixtures -count=1 -v
node tools/ui-preview.mjs
```

Đã dùng Impeccable để rà soát luồng, trạng thái và hệ thống thành phần;
Taste để kiểm tra nội dung, tương phản và độ rộng. `look.mjs` kiểm tra 1440,
1024, 768, 390, 320 px (320 có reduced motion): sau sửa bản xem trước không
còn finding. Đây là kết quả của trình mô phỏng offline từ payload Go;
font, kích thước nút và bố cục thực tế vẫn do client Discord quyết định.
Các nút bản xem trước chỉ chuyển fixture, không gọi API hoặc thay đổi số dư.
Luồng 11 bước qua bộ sưu tập, trang cá nhân, lịch hồi lượt, trợ giúp và quay về
bằng Enter hoàn tất 11/11 ở cả 1440 px và 390 px. Fixture trống, lỗi và thành
công được kiểm tra riêng; không thay cho kiểm tra ứng dụng Discord thật.
Kết quả được lưu trong [báo cáo giao diện](ui-review.json) và
[ảnh tổng hợp](ui-review.jpg); kịch bản kiểm tra ở [ui-task.json](ui-task.json).
Sau khi tách ID menu khỏi nút phân trang, đã tạo lại payload/HTML và kiểm tra
hai menu trong cả khung desktop/mobile bằng Chromium: 4/4 đạt, không có lỗi
console. Phần `menuRegression` trong báo cáo ghi riêng lần kiểm tra chức năng
này; ảnh tổng hợp và số đo bố cục giữ kết quả lần kiểm tra trước.

## Kiểm tra v2.1.0 ngày 31/12/2026

- `internal/game`: kiểm tra lượt bảo đảm khi quay lẻ hoặc giữa/cuối gói 10,
  đặt lại bộ đếm khi trúng sớm, mảnh, thay đổi mức sao và giữ nguyên giá Scout.
  Lỗi ghi hồ sơ hoàn tác cả bộ đếm, mảnh, ví, lịch sử quay và khóa giao dịch.
  Kiểm tra bấm nâng sao đồng thời, hai buổi tập cạnh tranh, thiếu tiền, chọn
  chỉ số thấp nhất và xác nhận qua 00:00 UTC+7.
- `internal/store`: hồ sơ v2.0.x giữ số dư, tổng điểm, dữ liệu mở rộng, lịch sử,
  khóa và kênh tin qua rollback, truy cập đồng thời, khởi động lại và khôi phục
  snapshot. Thử cả lịch sử quá 10 đợt, bản ghi lỗi, thiếu `is_new` và phiên bản
  hồ sơ mới hơn khả năng hỗ trợ.
- `internal/bot`: phản hồi riêng, giới hạn 100 ký tự cho ID, tên dài/Unicode,
  chọn đúng người sau khi thứ tự thay đổi, kiểm tra người bấm, mức sao và ngày
  hiển thị; đối chiếu lịch sử và file xuất. Kiểm tra log khởi động chỉ ghi số
  hồ sơ và trạng thái thiết lập. `internal/render` kiểm tra chữ tiếng Việt,
  nhãn mảnh, bảo đảm và đủ 5 sao trên PNG.
- Chromium ở 1.440, 1.024, 768, 390 và 320 px: 143 trạng thái mẫu mỗi độ rộng,
  1.012 lượt chuyển bằng nút/menu mỗi độ rộng trong hai khung, không phát hiện
  tràn ngang, lỗi console hoặc yêu cầu mạng. Luồng [20 bước](ui-task.json)
  đạt ở 1.440 và 390 px. Dữ liệu mẫu tái tạo giống từng byte qua hai lần chạy.
  Trang HTML mô phỏng nội dung; cần kiểm tra riêng trải nghiệm trên Discord.

## Kiểm tra v2.2.0 ngày 31/12/2026

- `internal/search`: kiểm tra bộ lọc Việt/Anh, tên nhân vật trong thông báo dài,
  kết quả web và danh sách nhân vật trên banner. Truy vấn “Umamusume Gold Ship”
  loại được bài chỉ nói về Gold City. Phân biệt Global và JP, ngày đăng và
  khoảng thời gian mở banner. Kiểm tra
  từng nguồn khi bị giới hạn HTTP 429, quá dung lượng hoặc chuyển hướng, gộp
  yêu cầu trùng, hủy tác vụ và giới hạn số lượt tìm đồng thời. `Live` bỏ qua
  cache; `/web-search` giữ nguyên thời điểm tra cứu khi dùng lại nguồn.
- `internal/remote` và `internal/bot`: mô phỏng Gemini, URL Context và Discord.
  Kiểm tra câu trả lời riêng tư, nút mở nguồn, số nguồn và đoạn trích khớp,
  từ chối metadata thiếu/sai trang, lỗi mô hình, hết lượt, thời hạn, giới hạn
  Embed, thông báo cũ và cách trả nguồn dự phòng. Kiểm tra `/ask` không gửi
  câu hỏi tới chỉ mục web. Không dùng thông tin đăng nhập trong các bài này.
- `internal/game` và `internal/bot`: kiểm tra chọn 3 nhân vật, quyền sở hữu,
  đội hình đổi giữa lúc mời và nhận, hết hạn, từ chối, hủy và nhận lời đồng thời.
  Kiểm tra hai lời mời ngược chiều, lỗi ghi phiên, lỗi Discord khi gửi lời mời
  và khi sửa tin sau trận. Xác nhận mỗi cặp chỉ có một kết quả/ngày/server,
  không trừ Carats. Đối chiếu điểm, hiệu số, đồng hạng, top 10, 5 trận gần nhất,
  đổi tuần theo UTC+7, khôi phục snapshot và khởi động lại.
- Lần kiểm tra công khai lúc 11:39 UTC+7 với `GOMAXPROCS=2`, `GOMEMLIMIT=512MiB`:
  hai truy vấn web (Umamusume, Hà Nội) và hai truy vấn tin (Global, JP) đều có
  5 kết quả. API banner trả 4 banner JP trong thời gian mở. Các nguồn gồm Mwmbl,
  Wikipedia Việt/Anh và Umapyoi; kết quả có thể thay đổi theo thời điểm và IP.
  Để chạy lại: `UMAGP_TEST_PUBLIC_SEARCH=1 go test ./internal/search -run TestPublicSearchLive -count=1 -v`
  trong shell POSIX. Bài này không gọi Gemini hoặc Discord.
- Trên bản sao SQLite của host, `--check` tạo `teams`, `league_matches` và
  chỉ mục `league_week`. Đối chiếu toàn bộ bản ghi của 10 bảng cũ theo thứ tự
  khóa, kiểm tra `integrity_check`, `foreign_key_check` và đọc lại hồ sơ sau
  khi đóng rồi mở lại database. Các bảng cũ và cấu hình không đổi. Kiểm thử
  dùng thư mục tạm, không mở trực tiếp hoặc ghi đè database đang hoạt động.
- Chromium ở 1.440, 1.024, 768, 390 và 320 px: 175 trạng thái, 1.192 lượt
  tương tác mỗi độ rộng. Luồng bàn phím, chọn đội, nhận lời, chuyển tuần và mở
  nguồn trong bản xem trước đều đạt. Không phát hiện tràn ngang, lỗi console
  hoặc yêu cầu mạng. Kết quả trên ứng dụng Discord cần kiểm tra riêng.

## Kiểm tra v2.2.1 ngày 02/01/2027

- `tools/validate.ps1 -Version 2.2.1 -Race`: module, `go vet`, toàn bộ unit test
  và race detector đều đạt; coverage 68.5%. Hợp đồng 40 lệnh gốc và 48 lệnh bổ
  sung khớp, migration/snapshot giữ nguyên dữ liệu và `--check` báo `version=2.2.1`.
  Báo cáo chi tiết ở [validation-results.json](validation-results.json).
- Bổ sung kiểm thử hồi quy cho vòng đời phiên và payout, trích dẫn web, sao lưu
  và khôi phục SQLite, nhập dữ liệu, ngày/nguồn tin, làm sạch và chống trùng nội
  dung, giới hạn render, cắt chuỗi theo grapheme, chặn IP nội bộ/đặc biệt,
  giới hạn AI, cấu hình và công cụ kiểm tra. Các bài test chạy trong môi trường
  tạm, không gọi Discord/Gemini và không sửa dữ liệu thật.
