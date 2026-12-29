# Kiểm thử và hiệu năng

## Phạm vi

Unit test chạy offline với SQLite tạm, HTTP giả lập, ảnh một màu và fixture
HTML/RSS. Không cần token và không gửi tin tới Discord.

Các nhóm kiểm tra gồm:

- Registry có 70 tên lệnh duy nhất, 30 mã tính năng mới, option bắt buộc đúng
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
compiler phù hợp.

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
