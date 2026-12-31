# Phát triển và review

## Công cụ Go

Bot đã được viết lại bằng Go trong PR #1. Bản Python trùng chức năng và ba
script Python được bỏ khỏi cây mã hiện tại; có thể tra lại toàn bộ ở commit
[`2935113`](https://github.com/wiothemilo-lang/Umagpbot/tree/2935113dddbc3d8b88059e45ed526e8adedce3e5).
`user_data.json` và `seen_news.json` được giữ nguyên; Go vẫn import định dạng cũ.

```sh
go build -o dist/umagpbot ./cmd/umagpbot
go run ./tools/check-compatibility --binary dist/umagpbot --verify-history
go run ./tools/verify-migration --source . --db data/umagp.db
go test ./... -count=1
```

Trên Windows, thêm `.exe` vào tên binary. Công cụ đầu chỉ gọi
`--list-commands` của binary đáng tin cậy. Công cụ thứ hai mở SQLite read-only,
không tạo database thiếu và không in ID hoặc nội dung hồ sơ khi có sai lệch.
Chỉ đối chiếu database/snapshot vừa import, trước khi bot ghi giao dịch mới.

Hợp đồng JSON được trích một lần bằng AST từ 40 lệnh Python ở commit
`646c77f`, trước khi bỏ mã Python. Nó lưu tên/thứ tự/kiểu/required của option,
literal choices, cờ admin và SHA-256 của Git blob nguồn. Test kiểm tra cả
88 lệnh và 48 feature ID; không phân tích cú pháp Python trong Go.
`--verify-history` cần lịch sử Git đầy đủ; CI checkout `fetch-depth: 0`.

Kết quả benchmark Python trong `docs/baseline.json` là hồ sơ lịch sử. Script
cũ chỉ đo triển khai Python; việc đổi nó thành Go sẽ thay đổi đối tượng đo.
Các benchmark Go được duy trì trong `internal/game` và `internal/render`.

### Bản phát hành v2.2.0

`tools/validate.ps1` lấy phiên bản từ `deploy/release.json`. Khi chuẩn bị bản mới
trên Windows, truyền `-Version 2.2.0 -Race` trước khi cập nhật manifest. Script
dùng `-trimpath -buildvcs=false`, cô lập thư mục chạy các lệnh SQLite, xuất
`docs/validation-results.json` và tạo hai binary trong `dist/`. Đối chiếu SHA-256
với artifact Linux của workflow `Node launcher` trước khi phát hành.

Kiểm thử thường dùng HTTP mô phỏng. Để kiểm tra dịch vụ tra cứu thật, đặt
`UMAGP_TEST_PUBLIC_SEARCH=1` riêng cho `go test ./internal/search -run TestPublicSearchLive -count=1 -v`.
Bài này chỉ truy vấn từ khóa mẫu công khai, không cần cấu hình Gemini hay Discord.

Phông [Be Vietnam Pro Bold](https://github.com/google/fonts/tree/beb9d301cb48781efa4443109be639bd0615ab8c/ofl/bevietnampro)
được nhúng nguyên bản kèm [giấy phép SIL OFL 1.1](../internal/render/fonts/OFL.txt).
`--font-license` in giấy phép trước khi đọc cấu hình hoặc mở SQLite. Giữ nguyên
định dạng tệp nhúng theo `.gitattributes` để tạo cùng binary trên Windows và Linux.

## Reviewer miễn phí

- [Skylos](https://github.com/duriantaco/skylos), Apache-2.0: quét bảo mật,
  secrets và mã không dùng; quality gate, annotation và review comment cho PR.
  PR so với base; push vào `main` quét toàn bộ. Tối đa 15 comment/lần review.
- [reviewdog](https://github.com/reviewdog/reviewdog), MIT: đưa chẩn đoán
  `go vet` vào PR; job thất bại khi có chẩn đoán hoặc khi `go vet` lỗi.

Đây là phân tích tĩnh tự động. Không dùng LLM, API key trả phí, trial hoặc
Skylos Cloud. Với repository công khai, workflow dùng GitHub-hosted runners
theo [chính sách Actions](https://docs.github.com/en/billing/managing-billing-for-your-products/managing-billing-for-github-actions/about-billing-for-github-actions).
Skylos là công cụ bên ngoài dùng Python trên runner; mã bot/công cụ bảo trì và
workflow kiểm thử Go không còn phụ thuộc Python.

Action được pin theo commit SHA. Workflow dùng `pull_request`, không dùng
`pull_request_target`; checkout không lưu credentials. Chỉ job review có
`pull-requests: write`. Không cấp OIDC, token Skylos hay khóa AI; không upload
báo cáo lên Skylos Cloud. Báo cáo nằm trong artifact GitHub Actions.
PR từ fork vẫn có scan/annotation, bỏ bước đăng review dùng token ghi.
Job Skylos chuẩn bị metadata các package Go trước khi scan để lượt tải/build
dependency đầu tiên không chiếm timeout 60 giây của engine.

`skylos.toml` chặn mọi finding critical/high và secret. Sáu cảnh báo medium
hiện có liên quan `math/rand` trong game, đua và Giveaway vẫn hiện trong báo
cáo; tổng cảnh báo bảo mật tối đa là 6. Không dùng các lựa chọn ngẫu nhiên này
cho token bảo mật hoặc phần thưởng có giá trị tiền thật. PR dùng policy từ
base branch; policy mới có hiệu lực cho các PR sau khi merge.

CI và reviewer phải thành công trước khi merge thủ công trong đợt thay đổi này.
Workflow không tự bật branch protection và không tự merge PR tương lai.
Badge trạng thái phản ánh workflow trên `main`, không xác nhận bot đã triển
khai hoặc đã được kiểm thử trực tiếp với Discord/Gemini.
