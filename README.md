# cull — 自架照片挑選服務

業餘攝影愛好者一次拍攝會產生大量照片（含 RAW 與影片），先丟到 Linux 主機上。**cull** 提供一個響應式網頁介面，讓你快速逐張挑圖；被淘汰的檔案會**搬移**到一個指定的 holding 目錄等你日後**手動刪除**——服務本身**永不刪檔**。

- **三種挑選行為**
  - **保留 (keep)**：標記留下，不再出現在待審清單。
  - **略過 (skip)**：暫不決定，下次仍會出現在待審清單。
  - **移除 (remove)**：搬移到 `rejected_root` 目錄（不刪除），可隨時 **undo** 還原。
- **相似照偵測**：以感知雜湊 (pHash) + 連拍時間鄰近自動把相近的照片分組，列表上標示「+N 相似」，方便在一組相似照中挑最佳。
- **多格式**：JPEG/PNG（純 Go）、RAW（exiftool 抽內嵌預覽）、HEIC/影片（ffmpeg）。Go 核心 **CGO-free**，外部工具缺席時優雅降級為佔位圖。
- **單一執行檔**：網頁 UI 以 `go:embed` 內嵌，部署只需一個 binary + 選用的媒體工具。

## 架構

```
INBOX 來源目錄 ──掃描──▶ SQLite(metadata) ──▶ REST/JSON API + 內嵌 Web PWA
       │                      ▲                         │
       └─ 縮圖/pHash/EXIF ─────┘        remove ──▶ Mover ──▶ _rejected/ (等你手動刪)
          worker pool                            (atomic rename + undo 紀錄)
```

模組：`internal/scanner`（走訪 + fsnotify + 週期 reconcile）、`internal/media`（縮圖/外部工具）、`internal/similarity`（BK-tree + union-find 分群）、`internal/worker`（背景管線）、`internal/mover`（安全搬移 + undo）、`internal/api`（HTTP）、`internal/store`（SQLite）。

## 快速開始

```bash
make build                       # 產生 bin/culld（CGO-free）
cp deploy/config.example.yaml config.yaml   # 編輯 sources / rejected_root
./bin/culld -config config.yaml
# 開啟 http://localhost:8080
```

或用 Docker（已內含 ffmpeg / exiftool / libraw）：

```bash
cd deploy && docker compose up --build
```

systemd 自架見 `deploy/culld.service`。

### Synology DSM

支援 Synology NAS（改過的 Linux）：掃描時自動略過 DSM 的 `@eaDir` / `#recycle` / `#snapshot` 等系統目錄、提供 amd64/arm64/armv7 純靜態 binary、並會在 Entware (`/opt/bin`) 與 DSM 套件路徑自動尋找 ffmpeg/exiftool。完整步驟（Container Manager 與任務排程器兩種方式）見 **[deploy/synology.md](deploy/synology.md)**。

```bash
make build-all          # 產生 bin/culld-linux-{amd64,arm64,armv7}
make docker-multiarch   # 多架構映像給 Container Manager
```

## 鍵盤快捷（在單張放大檢視）

`K`/`P` 保留 · `S`/`空白` 略過 · `X`/`Del` 移除 · `←`/`→` 換張 · `Enter` 放大 · `U` 復原

## REST API（節錄，`/api/v1`）

| Method | Path | 說明 |
|---|---|---|
| GET | `/photos?state=&media_type=&sort=&cursor=&limit=` | 列表（keyset 分頁，含 `similar_count`）|
| GET | `/photos/{id}/similar` | 同相似組的其他照片 |
| GET | `/photos/{id}/thumb?size=grid\|preview` | 縮圖 |
| GET | `/photos/{id}/original` | 原檔（支援 Range）|
| POST | `/photos/{id}/keep` \| `/skip` \| `/remove` | 三種挑選行為 |
| POST | `/photos/bulk` | 批次操作，回傳 `batch_id` |
| POST | `/undo` | 還原（可帶 `batch_id`，否則還原最後一筆）|
| GET | `/trash/summary` | 淘汰區檔案數/大小（服務不刪，只列出）|
| POST | `/recluster` | 重新計算相似分群 |
| GET | `/stats`, `/events`(SSE) | 統計 / 即時進度 |

## 安全性

- 服務**只搬不刪**。`trash/summary` 只列出 `rejected_root` 的內容與路徑供你手動 `rm`。
- 搬移優先使用原子 `rename(2)`；跨檔案系統時退回 copy + 驗 SHA-256 + unlink。建議 `rejected_root` 與來源同一檔案系統。
- 目的地碰撞時：內容相同視為去重、不同則加 `~N` 後綴，永不覆蓋。

## 開發

```bash
make test   # 單元 + 端對端（httptest）測試
make vet
```
