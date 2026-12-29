# Đánh giá hiệu năng và lựa chọn ngôn ngữ cho UmaGP Bot

> Tài liệu khảo sát trước khi triển khai. Bản Go hiện được bổ sung trong
> `cmd/` và `internal/`; trạng thái triển khai, thay đổi và hướng dẫn mới nằm
> trong [README](README.md) và [docs/VALIDATION.md](docs/VALIDATION.md).
> Mã Python và script benchmark được nhắc bên dưới hiện chỉ còn trong
> [commit lịch sử 2935113](https://github.com/wiothemilo-lang/Umagpbot/tree/2935113dddbc3d8b88059e45ed526e8adedce3e5).

## Kết luận

**Chọn Go cho bản viết lại**, dùng SQLite để lưu dữ liệu, HTTP client dùng lại
kết nối, và giới hạn số tác vụ dựng ảnh/gọi AI chạy đồng thời.

Go phù hợp với ba nhóm công việc đang có: xử lý sự kiện Discord, nhiều yêu cầu
HTTP độc lập và dựng ảnh bằng CPU. Goroutine hỗ trợ xử lý đồng thời; các vòng
lặp xử lý ảnh có thể chạy trên nhiều lõi CPU. `net/http`, `context`, công cụ
benchmark, race detector và pprof đáp ứng phần lớn nhu cầu vận hành. Có thể
đóng gói ứng dụng thành executable cho Windows/Linux; cần chọn driver SQLite
và bộ dựng ảnh phù hợp nếu muốn build không phụ thuộc CGO.

Đây là lựa chọn kỹ thuật dựa trên mã nguồn và công việc của bot. Chưa có bản Go
để đo mức tăng tốc, mức dùng RAM hoặc thông lượng. Cần đo lại trên máy triển khai
trước khi cam kết các con số này. Go vẫn có garbage collector; cần giới hạn
bộ nhớ đệm và số ảnh được giải mã đồng thời.

**Phạm vi đã thực hiện:** clone, đọc toàn bộ mã nguồn, kiểm tra cú pháp Python,
đối chiếu thư viện Go và đo một số hàm hiện có. Chưa viết lại bot, chạy bot thật,
đổi dữ liệu hay push lên GitHub. `bot.py` và hai file dữ liệu được giữ nguyên.

## 1. Hiện trạng repo

- Repo: <https://github.com/wiothemilo-lang/Umagpbot>
- Commit khảo sát: `646c77f` trên nhánh `main`.
- `bot.py`: **3.849 dòng**, **40 slash command**, 4 vòng tác vụ nền.
- 7 nguồn tin: Official, Game8, 2 kênh YouTube, 2 tài khoản X, Facebook.
- Discord dùng `discord.py`; HTTP dùng `aiohttp`; RSS dùng `feedparser`;
  HTML dùng BeautifulSoup; AI dùng Google Gen AI SDK; đồ họa dùng Pillow.
- Lưu trữ gồm `seen_news.json` và `user_data.json`; bản clone có 4 hồ sơ người
  dùng. Quy mô này chưa đủ để kết luận bot đang quá tải trong thực tế.
- Repo chưa có test, benchmark, hướng dẫn triển khai hoặc file khóa phiên bản
  dependency. `requirements.txt` gồm 8 package không khóa phiên bản.

Các giả định cho đề xuất: một tiến trình bot trên một máy/VPS, tiếp tục dùng
Discord Gateway và các API hiện có. Chưa có số liệu CPU/RAM của máy chạy thật,
số interaction đồng thời, quota Gemini hoặc yêu cầu chạy nhiều replica.

## 2. Những phần cần tối ưu khi viết lại

### 2.1. Đọc/ghi toàn bộ JSON trong luồng xử lý sự kiện

Vị trí: `bot.py:232–309`, `2970–2983`, `3250–3258`, `3491–3545`.

Mỗi lần cộng/trừ Carats hoặc thay đổi hồ sơ thường đọc toàn bộ danh sách người
dùng rồi ghi lại toàn bộ file với `indent=2`. Chi phí tăng theo tổng số hồ sơ,
dù chỉ sửa một người. I/O và JSON đồng bộ đang chạy trong các hàm async, chiếm
thời gian của event loop. Bảng xếp hạng cũng đọc toàn bộ file và sort hai lần.

Ghi trực tiếp bằng `open(..., "w")` có thể để lại file dở dang khi tiến trình
dừng giữa chừng. Hàm đọc bắt mọi exception rồi trả dữ liệu mặc định, có nguy cơ
che lỗi dữ liệu và tạo điều kiện ghi đè dữ liệu cũ.

**Thiết kế đề xuất:** SQLite; cập nhật đúng bản ghi bằng transaction; kiểm tra
số dư và trừ tiền trong cùng giao dịch; unique constraint cho điểm danh theo
ngày; index cho bảng xếp hạng. Bật foreign keys, cấu hình WAL và busy timeout.
Không giữ transaction trong lúc chờ HTTP hoặc dựng ảnh. SQLite vẫn tuần tự hóa
writer; cần đo tải ghi và xử lý trạng thái bận.

### 2.2. Có thể ghi đè trạng thái hoặc đăng tin trùng giữa các tác vụ

Vị trí: `bot.py:2396–2469`, `2488–2522`, `2528–2594`, `3694–3701`.

`run_news_check` đọc một bản dữ liệu rồi thực hiện nhiều `await` trước khi ghi
lại. Trong khoảng đó, một interaction có thể đổi cài đặt hoặc lượt thích; lần
ghi cuối của tác vụ quét tin có thể làm mất cập nhật này. Quét thủ công và quét
định kỳ cũng có thể cùng thấy một bài chưa đăng.

Các đoạn cộng/trừ tiền hiện chạy đọc–sửa–ghi đồng bộ, không có `await` ở giữa.
Trong một event loop duy nhất chúng chặn các coroutine khác trong đoạn đó.
Khi chuyển sang nhiều goroutine, cần bảo vệ rõ ràng bằng transaction.

**Thiết kế đề xuất:** mỗi lần quét có cơ chế chống chạy chồng; mỗi tin có trạng
thái và khóa duy nhất trong DB; cập nhật từng trường/bản ghi. Lưu message ID
của Discord để đối soát khi lỗi. Transaction DB không tự bảo đảm gửi Discord
đúng một lần: crash giữa lúc gửi và ghi nhận kết quả vẫn cần xử lý riêng.

### 2.3. Gradient và tài nguyên ảnh được dựng lại nhiều lần

Vị trí: `bot.py:732–782`, `855–1022`, `1024–1189`.

`_make_rainbow_card` chạy hai vòng lặp Python để tính từng pixel. Mỗi thẻ 3★
trong ảnh gacha gọi hàm này cho cả nền và viền phát sáng. Font, mask, bóng và
một số thành phần tĩnh cũng được tạo lại nhiều lần.

Mã hiện tại đã đưa tác vụ dựng ảnh vào `asyncio.to_thread`. Điều này giúp giảm
việc chạy trực tiếp trên event loop; các vòng lặp Python tính pixel vẫn chịu
giới hạn GIL trong bản CPython dùng để đo.

**Thiết kế đề xuất:** Go dựng ảnh với cache có giới hạn cho gradient, mask,
font và nền tĩnh; resize thumbnail về kích thước dùng thực tế; nhóm xử lý ảnh
có số worker cấu hình được. Cache phải tránh chia sẻ buffer bị sửa giữa các
goroutine. Cần kiểm tra pixel hoặc ảnh tham chiếu để giữ bố cục hiện tại.

### 2.4. Kết nối HTTP và bộ nhớ đệm chưa được dùng lại đầy đủ

Vị trí: `bot.py:554–569`, `643–681`, `794–853`, `1230–1233`,
`2103–2131`, `2283–2287`, `3010–3036`.

Nhiều lệnh tạo rồi đóng `aiohttp.ClientSession`, làm hạn chế tái sử dụng kết nối
giữa các lệnh. Khi cache hết hạn, nhiều lời gọi cùng lúc có thể cùng tải một
danh sách nhân vật hoặc một thumbnail. Một số lệnh đọc tin tiếp tục quét cả 7
nguồn thay vì dùng kết quả quét vừa có.

**Thiết kế đề xuất:** dùng lại `http.Client`/transport, deadline cho từng yêu
cầu và cả tác vụ, giới hạn kết nối và số lần gọi theo dịch vụ. Dùng
`singleflight` cho cùng một lần làm mới cache; chỉ một tác vụ tải mỗi tài
nguyên, các tác vụ còn lại chờ kết quả. Có TTL, giới hạn dung lượng và thời
gian chờ trước khi thử lại sau lỗi.

Phải giới hạn số byte ngay khi đọc response. `download_image_file` hiện kiểm
tra 8 MiB sau khi đã đọc hết (`2085–2097`); tải thumbnail chưa có giới hạn
tương đương (`840–849`). Kiểm tra thêm kích thước ảnh trước khi giải mã.

### 2.5. Dựng ảnh và gọi Gemini dùng chung nhóm luồng mặc định

Vị trí: `bot.py:1238`, `1524–1527`, `1536–1565`, `2200`, `2294–2296`.

Các lời gọi `asyncio.to_thread` mặc định dùng cùng executor. Khi Gemini chậm
hoặc đang chờ retry, tài nguyên dùng cho dựng ảnh có thể bị ảnh hưởng.
`time.sleep` ở đây chạy trong worker của những đường gọi hiện có, nên không
thể quy trực tiếp nó thành thao tác sleep trên event loop.

**Thiết kế đề xuất:** client Gemini có context/deadline, số yêu cầu đồng thời
theo quota, hàng đợi có giới hạn và backoff theo lỗi tạm thời/`Retry-After`.
Tách giới hạn gọi AI với giới hạn dựng ảnh. Hủy công việc khi hết thời gian.
Kiểm tra đầy đủ schema JSON AI trả về: `gemini_edit_news_sync` mới kiểm tra hai
tiêu đề nhưng `build_news_payload` còn truy cập trực tiếp hai trường body.

### 2.6. So trùng văn bản chiếm CPU ngay trong tác vụ async

Vị trí: `bot.py:324–348`, `2432`, `2438`.

`SequenceMatcher` được gọi với tối đa 60 đoạn văn, có thể hai lượt cho một tin.
Mỗi lần lại chuẩn hóa và tách từ cho dữ liệu cũ.

**Thiết kế đề xuất:** cache dạng văn bản đã chuẩn hóa và tập từ; kiểm tra khớp
chính xác trước các phép so sánh đắt hơn. Dùng bộ test cố định để giữ nguyên
ngưỡng `0.58` và `0.55`. Go không có sẵn thuật toán `SequenceMatcher` trong
standard library; cần kiểm tra hành vi của bản port, gồm `autojunk`, trước
khi thay thế. Đổi thuật toán gần đúng có thể thay đổi tin được đăng.

### 2.7. Một phần độ trễ đến từ cách gọi dịch vụ và lịch chạy

- 7 nguồn **đã được lấy song song** bằng `asyncio.gather` (`2126–2127`).
- Riêng X thử lần lượt các mirror (`1757–1803`): mặc định tối đa 5 URL × 4
  giây timeout, thêm một URL nếu cấu hình RSS riêng. Đây là tổng timeout danh
  nghĩa khi mọi lần đều chờ hết hạn, chưa gồm chi phí xử lý.
- Biên tập, dịch dự phòng và gửi từng bài có nhiều bước chờ tuần tự
  (`2283–2330`, `2426–2461`). Sau mỗi lần đăng có `sleep(2)`.
- Chu kỳ quét mặc định là 10 phút. Thời gian đợi đến lần quét tiếp theo vẫn
  tồn tại dù tốc độ xử lý cục bộ được cải thiện.

Cần deadline cho cả lần quét, ghi nhận tình trạng từng nguồn và điều chỉnh
retry khi nguồn liên tục lỗi. Giữ thứ tự đăng và rate limit của Discord.
Độ trễ Gemini, website nguồn và giới hạn Discord cần được đo riêng.

## 3. Benchmark đã chạy

Công cụ lịch sử: [`tools/benchmark_baseline.py`](https://github.com/wiothemilo-lang/Umagpbot/blob/2935113dddbc3d8b88059e45ed526e8adedce3e5/tools/benchmark_baseline.py).
Kết quả đầy đủ: [`docs/baseline.json`](docs/baseline.json).

Windows x64, CPython 3.12.16, Pillow 12.0.0, 4 CPU logic. Mỗi trường hợp có
một lượt làm nóng và 5 lượt đo; bảng dưới dùng trung vị.

| Công việc của mã Python hiện tại | Trung vị |
| --- | ---: |
| Đọc–sửa–ghi JSON, 10 hồ sơ giả lập | 15,842 ms |
| Đọc–sửa–ghi JSON, 1.000 hồ sơ giả lập | 54,064 ms |
| Đọc–sửa–ghi JSON, 10.000 hồ sơ giả lập | 344,591 ms |
| Kiểm tra trùng với 60 đoạn, mỗi đoạn 159 ký tự | 66,438 ms |
| Kiểm tra trùng với 60 đoạn, mỗi đoạn 959 ký tự | 35,982 ms |
| Tạo một gradient 180 × 186 | 65,496 ms |
| Dựng ảnh gacha 10 thẻ 1★ | 240,684 ms |
| Dựng ảnh gacha 10 thẻ, có một thẻ 3★ | 369,464 ms |
| Dựng ảnh gacha 10 thẻ 3★, trường hợp thử tải CPU | 1.638,484 ms |
| Dựng thẻ sưu tập có 6 nhân vật 3★ | 572,947 ms |

Giới hạn diễn giải:

- Đây là phép đo từng hàm, chạy tuần tự, dùng hồ sơ giả lập và ảnh một màu.
  Không có tải mạng, Discord, Gemini, dịch hoặc ảnh nhân vật tải thật.
- Các hàm được trích theo danh sách cho phép từ AST; không import `bot.py`,
  đọc `.env`, tạo client Discord hoặc chạy tác vụ nền. Các hàm lưu hồ sơ chỉ
  được truyền đường dẫn file tạm; không ghi vào dữ liệu của repo.
- Cache file hệ điều hành đã được làm nóng. Hàm ghi gốc không gọi `fsync`;
  số liệu không phản ánh chi phí ghi bền vững của một transaction SQLite.
- Văn bản dài hơn có thể xử lý nhanh hơn trong dữ liệu thử do heuristic
  `autojunk` của `SequenceMatcher`; không suy rộng rằng mọi văn bản dài đều rẻ.
- Repo chỉ có 4 hồ sơ thật. Trường hợp 10.000 hồ sơ thể hiện cách chi phí tăng
  khi mở rộng. Trường hợp 10 thẻ 3★ dùng để thử tải CPU.
- Chưa đo RAM, throughput đồng thời, event-loop lag hoặc hiệu năng bản Go.
  Không dùng bảng này để tuyên bố một hệ số tăng tốc khi đổi ngôn ngữ.

Lệnh đã dùng trong bản Python lịch sử (không còn áp dụng cho cây mã Go hiện tại):

```powershell
uv run --no-project tools/benchmark_baseline.py --output docs/baseline-rerun.json
```

## 4. Thành phần Go đề xuất

| Phần | Lựa chọn |
| --- | --- |
| Discord Gateway, slash command, button, modal | `github.com/bwmarrin/discordgo` |
| HTTP, deadline, log | `net/http`, `context`, `log/slog` |
| Gemini | SDK chính thức `google.golang.org/genai`; giữ model qua cấu hình |
| RSS/Atom | `github.com/mmcdole/gofeed/v2`, khóa phiên bản khi triển khai |
| HTML | `golang.org/x/net/html` hoặc `github.com/PuerkitoBio/goquery` |
| Lưu trữ | `database/sql` + SQLite; ưu tiên driver không cần CGO |
| Ảnh | `image`, `image/draw`, `image/png`, `golang.org/x/image`; lớp vẽ bố cục riêng |
| Làm mới cache đồng thời | `golang.org/x/sync/singleflight` |
| Kiểm thử và đo | `testing`, `go test -bench`, race detector, pprof |

DiscordGo có ví dụ slash command, phân quyền, attachment, deferred response và
modal. SDK Gemini chính thức hỗ trợ `GenerateContent`, tương ứng cách bot hiện
đang sử dụng. Vẫn cần test tích hợp cho phiên bản dependency được khóa.

Cấu trúc dự kiến:

```text
cmd/umagpbot/          khởi động, tắt tiến trình có kiểm soát
internal/config/      biến môi trường, kiểm tra cấu hình
internal/discord/     đăng ký lệnh, router, button, modal, phân quyền
internal/news/        nguồn tin, lọc trùng, biên tập, điều phối đăng
internal/umapyoi/     API, chỉ mục nhân vật, cache và đồng bộ pool
internal/ai/          Gemini, dịch dự phòng, quota và retry
internal/game/        daily, gacha, quiz, race, guess, giveaway
internal/render/      font, gradient, bố cục ảnh, cache có giới hạn
internal/store/       SQLite, migration, transaction, import/export
```

## 5. Điều kiện giữ nguyên chức năng

1. Giữ đủ 40 lệnh, tên option/choice, tiếng Việt, phân quyền Admin, phản hồi
   riêng tư và phạm vi đăng ký theo `GUILD_ID` hiện tại. Duy trì các biến môi
   trường đang dùng; không tự đổi model Gemini.
2. Giữ `umagp:like`, `umagp:save`, `umagp:explain` để tương tác với tin cũ.
   Kiểm tra lại quyền trên server cho button và modal quản trị.
3. Giữ cách tạo ID tin và chuẩn hóa Unicode để dữ liệu `seen` cũ tiếp tục
   có hiệu lực. Regex `\w`, lowercase, cắt chuỗi theo ký tự và parse ngày
   cần test riêng khi chuyển từ Python sang Go.
4. Giữ múi giờ UTC+7, số dư ban đầu 15.000 Carats, daily +3.000, giá mỗi
   lượt scout 150, xác suất 3★/2★/1★ là 3%/18%/79%, và lượt cuối của
   gói 10 có tối thiểu 2★. Giữ cơ chế thưởng quiz, guess, race và sở hữu trùng.
5. Import đủ hồ sơ, bộ sưu tập, bookmark, lượt thích, archive, seen và cấu hình
   từ hai file JSON trong một transaction. Giữ bản gốc; đối chiếu tổng bản ghi
   và số dư sau import. Không cho hai bot cùng ghi dữ liệu thật khi chuyển đổi.
6. Lưu và phục hồi phiên mini-game/giveaway có thời hạn; quy định cách hoàn
   tiền nếu race bị gián đoạn. Hiện nhiều trạng thái này chỉ nằm trong RAM.
   Đây là cải thiện hành vi cần kiểm thử rõ ràng.
7. Đổi chức năng backup sang SQLite backup/snapshot nhất quán, có thể kèm
   export JSON. Không chỉ nén file `.db` trong lúc WAL đang hoạt động.
8. Giữ ảnh kết quả, font có hỗ trợ tiếng Việt, thông báo lỗi và fallback khi
   API lỗi. Bộ dựng ảnh Go cần được so ảnh tham chiếu; chưa xác minh tương
   đương pixel với Pillow.

Hiện cài đặt và hồ sơ được dùng chung toàn bot. Chuyển sang cấu hình/số dư
riêng từng guild là thay đổi sản phẩm cần quyết định riêng.

## 6. Thứ tự triển khai và nghiệm thu

1. **Đặc tả hành vi:** bộ test cho 40 lệnh, schema dữ liệu, xác suất và các
   mốc thời gian; fixture HTML/RSS và phản hồi API giả lập, không chứa token
   hoặc hồ sơ thật.
2. **Lưu trữ và logic game:** importer JSON, transaction số dư, điểm danh,
   sở hữu nhân vật, bookmark, lượt thích và bảng xếp hạng. Test nhiều yêu cầu
   cùng người dùng; không nhận thưởng hai lần hoặc chi vượt số dư.
3. **Client và nguồn dữ liệu:** Umapyoi, 7 nguồn tin, Gemini và dịch dự phòng;
   cache, deadline, retry, giới hạn dữ liệu tải về, xử lý lỗi độc lập từng nguồn.
4. **Discord và ảnh:** đủ lệnh/button/modal, nhóm xử lý ảnh có giới hạn,
   tác vụ nền và phục hồi phiên. Chỉ đăng ký/gửi vào guild thử nghiệm khi đã
   có thông tin kết nối phù hợp; kiểm tra reconnect và rate limit.
5. **Đo so sánh:** cùng máy, cùng fixture và cùng mức bền vững lưu trữ; đo
   p50/p95/p99, CPU, RSS, độ dài hàng đợi, thời gian xác nhận interaction và
   thời gian hoàn thành. Tách số liệu lệnh cục bộ, dựng ảnh và gọi dịch vụ.
   So sánh cả lúc cache trống và cache có dữ liệu.
6. **Chuyển đổi:** backup, dừng writer cũ, import và đối chiếu, bật bản mới.
   Kế hoạch quay lại bản cũ phải xử lý cả các thay đổi phát sinh sau chuyển đổi.

Chỉ kết luận tối ưu thành công khi giữ được chức năng và phép đo trên máy
triển khai cho thấy cải thiện. Đổi ngôn ngữ cần đi cùng các thay đổi lưu trữ,
cache và giới hạn công việc ở trên.

## Tài liệu đã đối chiếu

- [DiscordGo](https://github.com/bwmarrin/discordgo)
- [Ví dụ slash command](https://github.com/bwmarrin/discordgo/tree/master/examples/slash_commands)
- [Ví dụ modal](https://github.com/bwmarrin/discordgo/tree/master/examples/modals)
- [Google Gen AI Go SDK](https://github.com/googleapis/go-genai)
- [gofeed](https://github.com/mmcdole/gofeed)
