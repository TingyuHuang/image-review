# 在 Synology DSM 上部署 cull

Synology DSM 是改過的 Linux。cull 對 DSM 做了以下調整：

- **自動略過 DSM 系統目錄**：掃描時永遠跳過 `@eaDir`（DSM 縮圖/中繼資料快取）、`#recycle`（資源回收筒）、`#snapshot` / `#sharesnap`（Btrfs 快照）、`@tmp`、`lost+found` 等。否則 `@eaDir` 內成千上萬的 `SYNOPHOTO_THUMB_*.jpg` 會灌爆圖庫。
- **多架構**：提供 `linux/amd64`（Intel 機種）、`linux/arm64`、`linux/armv7`（ARM 機種）的純靜態 binary，免裝任何 runtime。
- **外部工具自動尋找**：除了 PATH，也會在 `/opt/bin`（Entware）與 `/var/packages/*/target/bin`（DSM 套件）找 ffmpeg / exiftool；找不到時 RAW/HEIC/影片以佔位圖優雅降級。

> 建議把 `rejected_root` 設在與來源**同一個 volume / shared folder**（例如 `/volume1/photo/_rejected`），搬移才會是原子 `rename`。跨 volume 會自動退回 copy + 驗證 + 刪除（較慢但安全）。

---

## 方式 A：Container Manager（Docker，推薦，DSM 7 x86 機種）

1. 套件中心安裝 **Container Manager**。
2. 把這個 repo 放到 NAS（或本機 build 後推映像）。專案根目錄執行：
   ```bash
   make docker-multiarch   # 或在 NAS 上：docker build -f deploy/Dockerfile -t cull:latest .
   ```
3. 準備 `config.yaml`（參考 `deploy/config.example.yaml`），把 `sources` 指到容器內路徑，例如：
   ```yaml
   sources:
     - /photos/inbox
   rejected_root: /photos/_rejected
   cache_dir: /var/cache/cull
   db_path: /var/cache/cull/db/cull.db
   ```
4. 用 compose 啟動（把 NAS 的相片共享資料夾掛進 `/photos`）：
   ```yaml
   # deploy/docker-compose.yml 已備好；把 volume 改成你的共享資料夾
   services:
     cull:
       image: cull:latest
       restart: unless-stopped
       ports: ["8080:8080"]
       environment:
         - PUID=1026   # 你的 DSM 使用者 uid（id 指令查）
         - PGID=100    # users 群組 gid
       volumes:
         - /volume1/photo:/photos
         - cull-cache:/var/cache/cull
         - ./config.yaml:/etc/cull/config.yaml:ro
   ```
   開啟 `http://<NAS-IP>:8080`。

> DSM 反向代理（控制台 → 登入入口 → 進階 → 反向代理）可把 cull 掛到子網域並上 HTTPS。建議搭配 cull 的 `auth.token` 啟用權杖。

---

## 方式 B：原生 binary + 排程器（ARM 機種或不想用 Docker）

1. 下載對應架構的 binary（`make build-all` 產生 `bin/culld-linux-{amd64,arm64,armv7}`）。用 `uname -m` 確認：`x86_64`→amd64、`aarch64`→arm64、`armv7l`→armv7。
2. 放到 NAS，例如 `/volume1/photo/.cull/culld`，並給執行權限：`chmod +x culld`。
3. 建 `/volume1/photo/.cull/config.yaml`（`sources` 用實體路徑如 `/volume1/photo/inbox`）。
4. **控制台 → 任務排程器 → 新增 → 觸發的任務 → 使用者定義的指令碼**：
   - 事件：**開機**
   - 使用者：擁有相片資料夾的帳號（或 root）
   - 指令：
     ```sh
     /volume1/photo/.cull/culld -config /volume1/photo/.cull/config.yaml >> /volume1/photo/.cull/cull.log 2>&1 &
     ```
5. 立即「執行」一次，瀏覽 `http://<NAS-IP>:8080`。

> 想裝 ffmpeg/exiftool 以支援 RAW/HEIC/影片：透過 **Entware**（裝到 `/opt/bin`）或 DSM 的 Media Server 套件；cull 會自動偵測。沒有也能用，只是那些格式顯示佔位圖。

---

## 疑難排解

- **圖庫出現一堆 thumbnail 小圖**：確認 cull 版本已內建 `@eaDir` 略過（本版本預設開啟）。如有自訂雜物資料夾，加到 `ignore_dirs`。
- **移除照片很慢**：`rejected_root` 可能跨 volume，走了 copy+verify。改設到同 volume。
- **RAW/HEIC/影片顯示「無預覽」**：該機未安裝 ffmpeg/exiftool。裝 Entware 後 cull 會在 `/opt/bin` 找到。
