"""Verify a copied JSON import without printing user IDs or profile contents."""

import argparse
import json
import pathlib
import sqlite3


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--source", type=pathlib.Path, required=True)
    parser.add_argument("--db", type=pathlib.Path, required=True)
    args = parser.parse_args()
    users = json.loads((args.source / "user_data.json").read_text(encoding="utf-8"))
    news = json.loads((args.source / "seen_news.json").read_text(encoding="utf-8"))
    db = sqlite3.connect(args.db.resolve().as_uri() + "?mode=ro", uri=True)
    assert db.execute("PRAGMA integrity_check").fetchone()[0] == "ok"
    rows = {uid: json.loads(raw) for uid, raw in db.execute("SELECT id,profile FROM users")}
    assert set(rows) == set(users), "Profile count differs"
    for uid, profile in users.items():
        for key, value in profile.items():
            assert rows[uid].get(key) == value, "Imported profile field differs"
    seen = {row[0] for row in db.execute("SELECT id FROM news WHERE state='seen'")}
    assert set(news.get("seen", [])) <= seen, "Seen article missing"
    likes = {(m, u) for m, us in news.get("likes", {}).items() for u in us}
    assert set(db.execute("SELECT message_id,user_id FROM likes")) == likes, "Likes differ"
    settings = {k: json.loads(v) for k, v in db.execute("SELECT key,value FROM settings")}
    for key, value in news.get("settings", {}).items():
        assert settings[key] == value, "Setting differs"
    assert settings["initialized"] == news.get("initialized", False)
    archive = [json.loads(row[0]) for row in db.execute("SELECT payload FROM news WHERE state='archive'")]
    expected_archive = news.get("archive", [])
    assert len(archive) == len(expected_archive), "Archive count differs"
    for article in expected_archive:
        assert any(all(saved.get(k) == v for k, v in article.items()) for saved in archive), "Archive field differs"
    assert {row[0] for row in db.execute("SELECT text FROM recent")} == set(news.get("recent_texts", []))
    print(json.dumps({"integrity_check": "ok", "profiles_verified": len(rows), "profile_fields_preserved": True, "seen_verified": len(seen), "likes_verified": len(likes), "archive_verified": len(archive), "settings_preserved": True}))


if __name__ == "__main__":
    main()
