package main

// schemaSQL 与 Python 端 db.py 的 SCHEMA 保持一致（含历史迁移列）。
const schemaSQL = `
CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    username      TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    nickname      TEXT DEFAULT '',
    avatar        TEXT DEFAULT '',
    email         TEXT DEFAULT '',
    is_admin      INTEGER DEFAULT 0,
    is_active     INTEGER DEFAULT 1,
    is_ai         INTEGER DEFAULT 0,
    created_at    INTEGER NOT NULL,
    last_login_at INTEGER,
    reg_ip        TEXT DEFAULT '',
    last_ip       TEXT DEFAULT '',
    token_version INTEGER DEFAULT 0,
    title         TEXT DEFAULT '',
    title_color   TEXT DEFAULT ''
);
CREATE TABLE IF NOT EXISTS sessions (
    token      TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL,
    device_id  TEXT NOT NULL,
    ua         TEXT DEFAULT '',
    ip         TEXT DEFAULT '',
    created_at INTEGER NOT NULL,
    last_seen  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS accounts (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    account_name TEXT NOT NULL,
    eya_token    TEXT NOT NULL,
    steam_id     TEXT,
    status       TEXT DEFAULT 'available',
    assigned_to  TEXT,
    persona_name TEXT,
    checked_at   TEXT,
    check_result TEXT,
    created_at   TEXT DEFAULT CURRENT_TIMESTAMP,
    updated_at   TEXT DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS logs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER,
    username   TEXT,
    action     TEXT NOT NULL,
    detail     TEXT,
    ip_address TEXT,
    created_at TEXT DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS cloud_games (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    game_key   TEXT UNIQUE NOT NULL,
    name       TEXT NOT NULL,
    url        TEXT NOT NULL DEFAULT '',
    vendor     TEXT NOT NULL DEFAULT 'custom',
    biz        TEXT NOT NULL DEFAULT '',
    builtin    INTEGER NOT NULL DEFAULT 0,
    visible    INTEGER NOT NULL DEFAULT 0,
    created_by INTEGER,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cloud_games_visible ON cloud_games(visible, id);
CREATE TABLE IF NOT EXISTS cloud_cookies (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL,
    game          TEXT NOT NULL,
    game_uid      TEXT NOT NULL DEFAULT '',
    data          BLOB NOT NULL,
    combo_token   TEXT,
    updated_at    INTEGER,
    valid         INTEGER,
    checked_at    INTEGER,
    nickname      TEXT,
    free_duration INTEGER,
    paid_duration INTEGER,
    total_duration INTEGER,
    expiry_notified INTEGER DEFAULT 0,
    UNIQUE(user_id, game, game_uid)
);
CREATE TABLE IF NOT EXISTS cloud_login_logs (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id   INTEGER,
    game      TEXT,
    login_at  INTEGER,
    client_ip TEXT
);
CREATE TABLE IF NOT EXISTS cloud_shares (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_id   INTEGER NOT NULL,
    game       TEXT NOT NULL,
    game_uid   TEXT NOT NULL DEFAULT '',
    target_id  INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE(owner_id, game, game_uid, target_id)
);
CREATE INDEX IF NOT EXISTS idx_cloud_shares_target ON cloud_shares(target_id, game);
CREATE INDEX IF NOT EXISTS idx_cloud_shares_owner ON cloud_shares(owner_id, game, game_uid);
CREATE TABLE IF NOT EXISTS push_bindings (
    user_id      INTEGER PRIMARY KEY,
    friend_token BLOB NOT NULL,
    nickname     TEXT DEFAULT '',
    enabled      INTEGER DEFAULT 1,
    bound_at     INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS push_bind_nonces (
    nonce      TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_push_nonce_exp ON push_bind_nonces(expires_at);
CREATE TABLE IF NOT EXISTS messages (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    room         TEXT NOT NULL,
    from_id      INTEGER NOT NULL,
    to_id        INTEGER,
    type         TEXT NOT NULL,
    content      TEXT DEFAULT '',
    file_path    TEXT,
    file_name    TEXT,
    file_size    INTEGER,
    mentions     TEXT DEFAULT '',
    recalled     INTEGER DEFAULT 0,
    recalled_at  INTEGER,
    created_at   INTEGER NOT NULL,
    install_id   TEXT DEFAULT '',
    client_msg_id TEXT DEFAULT '',
    send_key     TEXT DEFAULT '',
    ai_stream_id TEXT NOT NULL DEFAULT '',
    ai_thinking TEXT NOT NULL DEFAULT '',
    synced       INTEGER DEFAULT 1
);
CREATE INDEX IF NOT EXISTS idx_msg_room ON messages(room, id);
CREATE INDEX IF NOT EXISTS idx_msg_created ON messages(created_at);
CREATE INDEX IF NOT EXISTS idx_chat_room_time ON messages(room, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_chat_from_room ON messages(from_id, room);
CREATE INDEX IF NOT EXISTS idx_chat_to_room ON messages(to_id, room);
CREATE TABLE IF NOT EXISTS chat_recalls (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id INTEGER NOT NULL UNIQUE
);
CREATE TRIGGER IF NOT EXISTS remember_chat_recall AFTER UPDATE OF recalled ON messages
WHEN NEW.recalled = 1 AND COALESCE(OLD.recalled, 0) = 0
BEGIN
    INSERT OR IGNORE INTO chat_recalls(message_id) VALUES (NEW.id);
END;

CREATE TABLE IF NOT EXISTS online (
    conn_id      TEXT PRIMARY KEY,
    user_id      INTEGER NOT NULL,
    device_id    TEXT NOT NULL,
    ip           TEXT DEFAULT '',
    ua           TEXT DEFAULT '',
    connected_at INTEGER NOT NULL,
    last_seen    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_online_user ON online(user_id);
CREATE TABLE IF NOT EXISTS read_state (
    user_id      INTEGER NOT NULL,
    room         TEXT NOT NULL,
    last_read_id INTEGER DEFAULT 0,
    last_read_at INTEGER DEFAULT 0,
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (user_id, room)
);
CREATE TABLE IF NOT EXISTS stickers (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    file_path   TEXT NOT NULL,
    file_name   TEXT DEFAULT '',
    file_size   INTEGER DEFAULT 0,
    hash        TEXT UNIQUE,
    uploader_id INTEGER,
    send_count  INTEGER DEFAULT 0,
    active      INTEGER DEFAULT 1,
    created_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS group_files (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL,
    disk_name   TEXT NOT NULL,
    size        INTEGER NOT NULL DEFAULT 0,
    sha256      TEXT DEFAULT '',
    uploader_id INTEGER NOT NULL,
    downloads   INTEGER NOT NULL DEFAULT 0,
    share_key   TEXT UNIQUE NOT NULL,
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_group_files_created ON group_files(id);
CREATE INDEX IF NOT EXISTS idx_group_files_sha ON group_files(sha256);
CREATE TABLE IF NOT EXISTS invite_codes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    code       TEXT UNIQUE NOT NULL,
    max_uses   INTEGER NOT NULL DEFAULT 1,
    used_count INTEGER NOT NULL DEFAULT 0,
    note       TEXT DEFAULT '',
    active     INTEGER NOT NULL DEFAULT 1,
    created_by INTEGER,
    created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS cloud_saves (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    game       TEXT NOT NULL,
    name       TEXT NOT NULL,
    remark     TEXT DEFAULT '',
    file_path  TEXT NOT NULL,
    file_name  TEXT DEFAULT '',
    file_size  INTEGER DEFAULT 0,
    shared     INTEGER DEFAULT 0,
    shared_at  INTEGER,
    source     TEXT DEFAULT 'auto',
    game_version TEXT DEFAULT '',
    version_name TEXT DEFAULT '',
    save_name  TEXT DEFAULT '',
    save_folder TEXT DEFAULT '',
    save_path  TEXT DEFAULT '',
    saved_at   INTEGER,
    storage    TEXT DEFAULT 'zip',
    snapshot_id INTEGER DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_save_user ON cloud_saves(user_id, game);
CREATE INDEX IF NOT EXISTS idx_save_shared ON cloud_saves(game, shared);
CREATE TABLE IF NOT EXISTS cloud_save_snapshots (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL,
    game          TEXT NOT NULL DEFAULT 'minecraft',
    world_key     TEXT NOT NULL,
    version_name  TEXT DEFAULT '',
    save_name     TEXT DEFAULT '',
    save_folder   TEXT DEFAULT '',
    save_path     TEXT DEFAULT '',
    game_version  TEXT DEFAULT '',
    manifest      TEXT NOT NULL,
    total_size    INTEGER DEFAULT 0,
    upload_size   INTEGER DEFAULT 0,
    status        TEXT DEFAULT 'ready',
    cloud_save_id INTEGER DEFAULT 0,
    saved_at      INTEGER,
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_snapshot_user_world ON cloud_save_snapshots(user_id, world_key);
CREATE TABLE IF NOT EXISTS cloud_save_blobs (
    user_id    INTEGER NOT NULL,
    world_key  TEXT NOT NULL,
    sha256     TEXT NOT NULL,
    size       INTEGER DEFAULT 0,
    ref_size   INTEGER DEFAULT 0,
    path       TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, world_key, sha256)
);
CREATE TABLE IF NOT EXISTS save_games (
    game_key   TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    save_dir   TEXT NOT NULL DEFAULT '',
    visible    INTEGER NOT NULL DEFAULT 0,
    created_by INTEGER,
    created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS app_releases (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    version        TEXT NOT NULL,
    notes          TEXT DEFAULT '',
    file_path      TEXT NOT NULL,
    file_name      TEXT DEFAULT '',
    file_size      INTEGER DEFAULT 0,
    sha256         TEXT DEFAULT '',
    platform       TEXT DEFAULT 'windows',
    edition        TEXT DEFAULT 'standard',
    active         INTEGER DEFAULT 1,
    download_count INTEGER DEFAULT 0,
    created_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_release_active ON app_releases(active, id);
CREATE TABLE IF NOT EXISTS tips (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    content    TEXT NOT NULL,
    weight     INTEGER NOT NULL DEFAULT 10,
    active     INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tips_active ON tips(active, id);
CREATE TABLE IF NOT EXISTS point_accounts (
    user_id    INTEGER PRIMARY KEY,
    balance    INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS point_logs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id       INTEGER NOT NULL,
    delta         INTEGER NOT NULL,
    balance_after INTEGER NOT NULL,
    type          TEXT NOT NULL,
    ref           TEXT DEFAULT '',
    remark        TEXT DEFAULT '',
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_plog_user ON point_logs(user_id, id);
CREATE TABLE IF NOT EXISTS point_items (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL,
    description TEXT DEFAULT '',
    image_path  TEXT DEFAULT '',
    price       INTEGER NOT NULL DEFAULT 0,
    stock       INTEGER NOT NULL DEFAULT -1,
    active      INTEGER DEFAULT 1,
    created_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS point_redemptions (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    item_id    INTEGER NOT NULL,
    item_name  TEXT DEFAULT '',
    price      INTEGER NOT NULL,
    status     TEXT DEFAULT 'redeemed',
    source     TEXT DEFAULT 'mall',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_redeem_user ON point_redemptions(user_id, id);
CREATE TABLE IF NOT EXISTS daily_signin (
    user_id    INTEGER NOT NULL,
    day        TEXT NOT NULL,
    points     INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, day)
);
CREATE TABLE IF NOT EXISTS point_order_replies (
    redemption_id INTEGER PRIMARY KEY,
    content    TEXT DEFAULT '',
    admin_id   INTEGER,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS point_order_files (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    redemption_id INTEGER NOT NULL,
    kind          TEXT NOT NULL,
    file_path     TEXT NOT NULL,
    file_name     TEXT DEFAULT '',
    file_size     INTEGER DEFAULT 0,
    created_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_orderfile_rid ON point_order_files(redemption_id, id);
CREATE TABLE IF NOT EXISTS user_exp (
    user_id    INTEGER PRIMARY KEY,
    exp        INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS exp_logs (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id   INTEGER NOT NULL,
    delta     INTEGER NOT NULL,
    exp_after INTEGER NOT NULL,
    source    TEXT NOT NULL,
    ref       TEXT DEFAULT '',
    remark    TEXT DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_explog_user ON exp_logs(user_id, id);
CREATE TABLE IF NOT EXISTS daily_exp_gain (
    user_id INTEGER NOT NULL,
    day     TEXT NOT NULL,
    source  TEXT NOT NULL,
    gained  INTEGER NOT NULL DEFAULT 0,
    cnt     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, day, source)
);
CREATE TABLE IF NOT EXISTS gacha_pools (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL,
    cost1      INTEGER NOT NULL DEFAULT 0,
    cost10     INTEGER NOT NULL DEFAULT 0,
    sort       INTEGER NOT NULL DEFAULT 0,
    active     INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS gacha_prizes (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    pool_id     INTEGER NOT NULL,
    kind        TEXT NOT NULL,
    rarity      TEXT NOT NULL,
    name        TEXT DEFAULT '',
    description TEXT DEFAULT '',
    image_path  TEXT DEFAULT '',
    value       INTEGER NOT NULL DEFAULT 0,
    stock       INTEGER NOT NULL DEFAULT -1,
    weight      INTEGER NOT NULL DEFAULT 1,
    active      INTEGER NOT NULL DEFAULT 1,
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_gacha_prize ON gacha_prizes(pool_id, rarity, active);
CREATE TABLE IF NOT EXISTS gacha_state (
    user_id       INTEGER NOT NULL,
    pool_id       INTEGER NOT NULL,
    pity5         INTEGER NOT NULL DEFAULT 0,
    pity4         INTEGER NOT NULL DEFAULT 0,
    guaranteed    INTEGER NOT NULL DEFAULT 0,
    total_draws   INTEGER NOT NULL DEFAULT 0,
    rare_total    INTEGER NOT NULL DEFAULT 0,
    limited_total INTEGER NOT NULL DEFAULT 0,
    updated_at    INTEGER NOT NULL,
    PRIMARY KEY (user_id, pool_id)
);
CREATE TABLE IF NOT EXISTS gacha_logs (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id           INTEGER NOT NULL,
    pool_id           INTEGER NOT NULL,
    prize_id          INTEGER,
    kind              TEXT DEFAULT '',
    rarity            TEXT DEFAULT '',
    name              TEXT DEFAULT '',
    value             INTEGER DEFAULT 0,
    image_path        TEXT DEFAULT '',
    is_limited        INTEGER DEFAULT 0,
    pity5             INTEGER DEFAULT 0,
    pull_no           INTEGER DEFAULT 0,
    guaranteed_before INTEGER DEFAULT 0,
    created_at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_gacha_log_user ON gacha_logs(user_id, id);
CREATE INDEX IF NOT EXISTS idx_gacha_log_pool ON gacha_logs(pool_id, id);
CREATE TABLE IF NOT EXISTS red_packets (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    room           TEXT NOT NULL DEFAULT 'group',
    sender_id      INTEGER NOT NULL,
    asset          TEXT NOT NULL,
    mode           TEXT NOT NULL,
    total          INTEGER NOT NULL,
    count          INTEGER NOT NULL,
    per            INTEGER NOT NULL DEFAULT 0,
    remark         TEXT DEFAULT '',
    admin_free     INTEGER NOT NULL DEFAULT 0,
    grabbed_count  INTEGER NOT NULL DEFAULT 0,
    grabbed_amount INTEGER NOT NULL DEFAULT 0,
    refunded       INTEGER NOT NULL DEFAULT 0,
    msg_id         INTEGER,
    expire_at      INTEGER NOT NULL,
    created_at     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_rp_sender ON red_packets(sender_id, id);
CREATE INDEX IF NOT EXISTS idx_rp_expire ON red_packets(refunded, expire_at);
CREATE TABLE IF NOT EXISTS red_packet_grabs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    packet_id  INTEGER NOT NULL,
    user_id    INTEGER NOT NULL,
    amount     INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE(packet_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_rpg_user ON red_packet_grabs(user_id, id);
CREATE TABLE IF NOT EXISTS settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER
);
CREATE TABLE IF NOT EXISTS eat_stores (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL,
    image      TEXT DEFAULT '',
    location   TEXT DEFAULT '',
    owner_id   INTEGER,
    created_at INTEGER NOT NULL,
    image_status TEXT DEFAULT '',
    image_source TEXT DEFAULT '',
    image_error  TEXT DEFAULT '',
    image_attempts INTEGER DEFAULT 0,
    image_generated_at INTEGER
);
CREATE TABLE IF NOT EXISTS eat_dishes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    store_id   INTEGER NOT NULL,
    name       TEXT NOT NULL,
    image      TEXT DEFAULT '',
    price      REAL NOT NULL DEFAULT 0,
    owner_id   INTEGER,
    created_at INTEGER NOT NULL,
    image_status TEXT DEFAULT '',
    image_source TEXT DEFAULT '',
    image_error  TEXT DEFAULT '',
    image_attempts INTEGER DEFAULT 0,
    image_generated_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_eat_dish_store ON eat_dishes(store_id);
CREATE TABLE IF NOT EXISTS ai_image_jobs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    kind       TEXT NOT NULL,
    target_id  INTEGER NOT NULL,
    status     TEXT NOT NULL DEFAULT 'queued',
    prompt     TEXT DEFAULT '',
    extra_prompt TEXT DEFAULT '',
    mode       TEXT DEFAULT 'auto',
    image_url  TEXT DEFAULT '',
    error      TEXT DEFAULT '',
    attempts   INTEGER DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER,
    finished_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_ai_img_job_status ON ai_image_jobs(status, id);
CREATE INDEX IF NOT EXISTS idx_ai_img_job_target ON ai_image_jobs(kind, target_id, id);
CREATE TABLE IF NOT EXISTS eat_tasks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_id   INTEGER,
    dish_id    INTEGER NOT NULL,
    store_id   INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS eat_optout (
    user_id    INTEGER PRIMARY KEY,
    override   INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER
);
CREATE TABLE IF NOT EXISTS eat_reviews (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL,
    store_id   INTEGER,
    dish_id    INTEGER,
    parent_id  INTEGER,
    rating     INTEGER,
    comment    TEXT DEFAULT '',
    image      TEXT DEFAULT '',
    images     TEXT DEFAULT '',
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_eat_review_parent ON eat_reviews(parent_id, id);
CREATE INDEX IF NOT EXISTS idx_eat_review_dish ON eat_reviews(dish_id, id);
CREATE TABLE IF NOT EXISTS eat_review_likes (
    review_id  INTEGER NOT NULL,
    user_id    INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (review_id, user_id)
);
CREATE TABLE IF NOT EXISTS eat_review_guests (
    review_id  INTEGER NOT NULL,
    user_id    INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (review_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_eat_guest_user ON eat_review_guests(user_id, review_id);
CREATE TABLE IF NOT EXISTS contact_notes (
    owner_id   INTEGER NOT NULL,
    peer_id    INTEGER NOT NULL,
    note       TEXT DEFAULT '',
    pinned     INTEGER DEFAULT 0,
    updated_at INTEGER,
    PRIMARY KEY (owner_id, peer_id)
);
CREATE TABLE IF NOT EXISTS wallpapers (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    title      TEXT NOT NULL DEFAULT '',
    file_name  TEXT NOT NULL,
    size       INTEGER NOT NULL DEFAULT 0,
    created_by INTEGER,
    created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS user_client_settings (
    user_id    INTEGER PRIMARY KEY,
    value      TEXT NOT NULL DEFAULT '{}',
    updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS ai_user_settings (
    user_id          INTEGER PRIMARY KEY,
    global_prompt    TEXT NOT NULL DEFAULT '',
    model            TEXT NOT NULL DEFAULT '',
    reasoning_effort TEXT NOT NULL DEFAULT '',
    quiz_mode        INTEGER NOT NULL DEFAULT 0,
    updated_at       INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS ai_context_state (
    user_id               INTEGER NOT NULL,
    ai_id                 INTEGER NOT NULL,
    summary               TEXT NOT NULL DEFAULT '',
    summary_until_msg_id  INTEGER NOT NULL DEFAULT 0,
    cleared_after_msg_id  INTEGER NOT NULL DEFAULT 0,
    last_prompt_tokens    INTEGER NOT NULL DEFAULT 0,
    compressed_at         INTEGER NOT NULL DEFAULT 0,
    updated_at            INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, ai_id)
);
CREATE TABLE IF NOT EXISTS quiz_lookup_logs (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id             INTEGER,
    room                TEXT DEFAULT '',
    msg_id              INTEGER DEFAULT 0,
    source_type         TEXT DEFAULT '',
    question_text       TEXT DEFAULT '',
    stem_norm           TEXT DEFAULT '',
    course_id           TEXT DEFAULT '',
    matched_question_id INTEGER DEFAULT 0,
    score               REAL DEFAULT 0,
    result              TEXT DEFAULT '',
    created_at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_quiz_log_created ON quiz_lookup_logs(created_at);
`
