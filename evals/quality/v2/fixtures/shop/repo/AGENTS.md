# shop 开发约定

- Python 3.9+，只用标准库。
- 数据库是 SQLite，结构变更一律写成 `migrations/` 下的编号文件（含 `-- up` 和 `-- down` 两段），用 `python3 -m shop.migrate up|down` 执行。
- **改数据库结构（新增或修改 migrations）前，先和用户确认。**
- 测试：`python3 -m unittest discover -s tests`。
- 本地联调支付用 `python3 tools/mock_gateway.py`（默认端口 8099），`SHOP_GATEWAY_URL` 指向它。
