# Giao diện Discord UmaGP

## Phạm vi

Chế độ **Operate**: người dùng xem hồ sơ, nhận thưởng và điều khiển bot trong
Discord. Giữ màu nhận diện xanh `#60cc3e`, tiếng Việt, Embed và thành phần gốc
của Discord. Discord quyết định font, độ rộng, focus, hover và chuyển động.
Không thêm website quản trị hoặc hiệu ứng chuyển động riêng.

## Quy ước

- `/uma-home` là điểm vào riêng tư. Ví, bộ sưu tập, trạng thái lượt và mục tiêu
  nằm trong các field có nhãn; nút ở ngay dưới kết quả.
- Điểm danh là nút xanh lá; nhận thưởng là nút primary; điều hướng là secondary.
  Nút chưa dùng được bị vô hiệu hóa. Mở bảng và chọn chỉ số không chi Carats.
- Thẻ nhân vật hiển thị số sao gốc và hiện tại, mảnh, tổng điểm và 5 chỉ số.
  Nút **Nâng** ghi số mảnh và cấp đích. Nút **Tập** chỉ xuất hiện sau khi chọn
  chỉ số và ghi rõ chi phí. Nút cũ bị từ chối khi cấp hoặc ngày tập đã thay đổi.
- Ảnh PNG Scout dùng Be Vietnam Pro Bold, nhãn **MỚI**, **+n mảnh** và **Bảo đảm**.
  Kết quả bằng chữ đi kèm để vẫn đọc được khi ảnh không tải. Thẻ sưu tập ưu tiên
  nhân vật yêu thích, tiếp theo là số sao hiện tại, tối đa 6 thẻ.
- Menu có placeholder và lựa chọn hiện tại. Danh sách tối đa 8 dòng/trang,
  có tổng số sau lọc, số trang và nút quay về. Trang ngoài phạm vi được co về
  trang hợp lệ khi dữ liệu thay đổi.
- Menu và nút có ID riêng trong mỗi message, kể cả nút bị vô hiệu hóa.
- Cập nhật bảng cá nhân ngay trên message hiện tại bằng deferred message
  update. Thao tác trên phiên công khai có xác nhận riêng tư.
- Nút cá nhân kiểm tra người sở hữu và hết hạn sau 15 phút; bảng hết hạn chỉ
  dẫn mở `/uma-home`. Không giữ từng bảng trong RAM hoặc database.
- Lỗi nêu việc chưa hoàn tất và cách phục hồi. Không đưa URL token, nội dung
  nhắc riêng hoặc ping ngoài ý muốn vào phản hồi công khai.
- Lịch ngày theo UTC+7; Discord tự hiển thị timestamp theo thiết lập người xem.

## Kiểm tra trực quan

`docs/ui-preview.html` là bản xem trước offline từ payload Go trong
`docs/ui-payloads.json`, gồm khung 360 px và khung máy tính, trạng thái trống,
thành công, lỗi, menu, phân trang, bảo đảm 3★, nâng sao và huấn luyện. Các mẫu
minh họa dùng một mức tăng cố định, trở lại số liệu gốc khi quay về danh sách.
Đây là trình mô phỏng để kiểm tra nội dung,
không xác nhận bố cục pixel hoặc hành vi client Discord thật. Kiểm thử Go xác
minh callback, quyền sở hữu, giao dịch và thay đổi dữ liệu.
