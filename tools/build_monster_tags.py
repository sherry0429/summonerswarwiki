#!/usr/bin/env python3
"""Build ``monster_tags.json`` from local monster ids and Swarfarm skill data.

Tags are derived from skill descriptions/effects and the bestiary role.  The
runtime only reads the generated JSON; this script is run when the local
catalogue changes.

Usage:
    python3 tools/build_monster_tags.py
    python3 tools/build_monster_tags.py --bestiary /tmp/bestiary.json --skills /tmp/skills.json
"""

import argparse
import json
import re
import time
import urllib.request
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DATA_DIR = ROOT / "bak" if (ROOT / "bak").is_dir() else ROOT
API_BASE = "https://swarfarm.com/api/v2/"
USER_AGENT = "summonerswarwiki-local/1.0"

TAG_LABELS = {
    "aoe_strip": "群体清除",
    "aoe_immunity": "群体免疫",
    "hp_damage": "体力输出手",
    "atk_damage": "攻击输出手",
    "breaker": "强拆输出手",
    "defense_break": "破甲位",
    "offturn_support": "回合外辅助",
    "speed_lead": "抢先辅助",
    "control": "控制辅助",
    "oblivion": "忘却",
    "interrupt": "打断辅助",
    "healer": "恢复辅助",
    "cleanse": "解除状态",
}

CONTROL_EFFECTS = {
    "Stun",
    "Freeze",
    "Threat",
    "Increase Cooltime",
    "Provoke",
    "Sleep",
    "Silence",
    "Oblivion",
    "Seal",
    "Suppression",
    "Curse of Death",
    "Demon Bag",
    "Mark",
    "Shadow Trap",
    "Shadow Tie",
}

OFFTURN_PHRASES = [
    "when an enemy", "whenever an enemy", "each time an enemy", "every time an enemy", "if an enemy",
    "when the enemy", "whenever the enemy", "each time the enemy", "every time the enemy", "if the enemy",
    "when enemies", "whenever enemies", "each time enemies", "every time enemies", "if enemies",
    "when an enemy's", "whenever an enemy's", "each time an enemy's", "every time an enemy's",
    "when the enemy's", "whenever the enemy's", "each time the enemy's", "every time the enemy's",
    "when an ally", "whenever an ally", "each time an ally", "every time an ally", "if an ally",
    "when the ally", "whenever the ally", "each time the ally", "every time the ally", "if the ally",
    "when allies", "whenever allies", "each time allies", "every time allies", "if allies",
    "when an ally's", "whenever an ally's", "each time an ally's", "every time an ally's",
    "when you're attacked", "when you are attacked", "when attacked",
    "when you receive damage", "when you take damage",
    "when you get a critical hit", "when you receive a critical hit",
    "when you take fatal damage", "when you receive fatal damage",
    "when hit by a critical hit", "when you are hit by a critical hit", "when you're hit by a critical hit",
    "when you receive hp recovery", "when you're granted hp recovery",
    "when you fall under an inability effect", "when you're inflicted with",
    "when you receive a harmful effect", "when you're granted a harmful effect", "when you are granted a harmful effect",
    "when your hp falls below", "when your hp is lower than",
    "at the start of the battle", "at the beginning of the battle", "at the end of the battle",
    "when the battle starts", "when the battle begins", "when the battle ends",
    "at the start of each turn", "at the end of each turn",
    "when a turn ends", "when a turn starts", "when the turn ends", "when the turn starts",
    "on the moment of death", "when you die", "when you're defeated", "when you are defeated",
    "when you're killed", "when you are killed", "when you're revived", "when you are revived",
    "when you're granted", "when you are granted", "when you're healed", "when you are healed",
]

ENEMY_TRIGGER_PHRASES = [
    "when an enemy", "whenever an enemy", "each time an enemy", "every time an enemy", "if an enemy",
    "when the enemy", "whenever the enemy", "each time the enemy", "every time the enemy", "if the enemy",
    "when enemies", "whenever enemies", "each time enemies", "every time enemies", "if enemies",
    "when an enemy's", "whenever an enemy's", "each time an enemy's", "every time an enemy's",
    "when the enemy's", "whenever the enemy's", "each time the enemy's", "every time the enemy's",
    "when an ally is attacked", "whenever an ally is attacked", "each time an ally is attacked", "every time an ally is attacked", "if an ally is attacked",
    "when an ally receives damage", "whenever an ally receives damage", "each time an ally receives damage", "every time an ally receives damage",
    "when an ally is granted a harmful effect", "whenever an ally is granted a harmful effect",
    "when an ally is defeated", "when an ally dies", "whenever an ally dies", "each time an ally dies", "every time an ally dies",
    "when you're attacked", "when you are attacked", "when attacked",
    "when you receive damage", "when you take damage",
    "when you get a critical hit", "when you receive a critical hit",
    "when you take fatal damage", "when you receive fatal damage",
    "when hit by a critical hit", "when you are hit by a critical hit", "when you're hit by a critical hit",
    "when you receive hp recovery", "when you're granted hp recovery",
    "when you fall under an inability effect", "when you're inflicted with",
    "when you receive a harmful effect", "when you're granted a harmful effect", "when you are granted a harmful effect",
    "when your hp falls below", "when your hp is lower than",
    "when a turn ends", "when the turn ends", "at the end of each turn", "at the end of the turn",
    "when the battle starts", "when the battle begins", "at the start of the battle", "at the beginning of the battle",
    "on the moment of death", "when you die", "when you're defeated", "when you are defeated", "when you're killed", "when you are killed",
]


def fetch_pages(url, delay):
    rows = []
    while url:
        request = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
        with urllib.request.urlopen(request, timeout=30) as response:
            payload = json.load(response)
        rows.extend(payload.get("results", []))
        url = payload.get("next")
        if url:
            time.sleep(delay)
    return rows


def load_bestiary(path):
    if path:
        return json.loads(Path(path).read_text(encoding="utf-8"))
    return fetch_pages(f"{API_BASE}monsters/?limit=100&page=1", 0.15)


def load_skills(path):
    if path:
        return json.loads(Path(path).read_text(encoding="utf-8"))
    return fetch_pages(f"{API_BASE}skills/?limit=100&page=1", 0.1)


def local_ids():
    ids = set()
    files = sorted((DATA_DIR / "monsters").glob("*.json"))
    base = DATA_DIR / "monsters.json"
    if base.is_file():
        files.append(base)
    for path in files:
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except Exception:
            continue
        if isinstance(data, dict):
            for key in ("data", "result", "rows", "monsters", "items"):
                if isinstance(data.get(key), list):
                    data = data[key]
                    break
        if not isinstance(data, list):
            continue
        for monster in data:
            if not isinstance(monster, dict):
                continue
            try:
                ids.add(int(monster.get("id", monster.get("monster_id"))))
            except (TypeError, ValueError):
                continue
    return ids


def is_damage_skill(skill):
    description = (skill.get("description") or "").lower()
    return bool(re.search(r"\b(attacks?|damage|inflicts?)\b", description)) and (skill.get("hits") or 0) > 0


def max_coeff(skill, stat):
    values = [float(x) for x in re.findall(r"([0-9.]+)\s*\*\s*\{" + stat + r"\}", skill.get("multiplier_formula") or "")]
    return max(values) if values else 0.0


def has_hp_damage(skill):
    return is_damage_skill(skill) and "MAX HP" in (skill.get("scales_with") or [])


def has_atk_damage(skill):
    return is_damage_skill(skill) and "ATK" in (skill.get("scales_with") or [])


def has_breaker(skill):
    return any(
        effect["effect"]["name"] in ("Ignore DEF", "Destroy HP", "Ignore Damage Reduction")
        for effect in skill.get("effects", [])
    )


def has_defense_break(skill):
    """70%+ listed chance to decrease Defense (0 means guaranteed)."""
    for effect in skill.get("effects", []):
        if effect["effect"]["name"] != "Decrease DEF":
            continue
        chance = effect.get("chance") or 0
        if chance == 0 or chance >= 70:
            return True
    return False


def has_oblivion(skill):
    return any(effect["effect"]["name"] == "Oblivion" for effect in skill.get("effects", []))


def has_control(skill):
    for effect in skill.get("effects", []):
        if effect["effect"]["name"] not in CONTROL_EFFECTS:
            continue
        chance = effect.get("chance") or 0
        aoe = bool(effect.get("aoe"))
        hits = skill.get("hits") or 1
        if chance >= 50 or aoe:
            return True
        effective = 1 - (1 - chance / 100.0) ** max(1, hits)
        if effective >= 0.5:
            return True
    return False


def has_any_control(skill):
    return any(effect["effect"]["name"] in CONTROL_EFFECTS for effect in skill.get("effects", []))


def has_atb_disrupt(skill):
    return any(
        effect["effect"]["name"] in ("Decrease ATB", "Absorb ATB", "Decrease ATB Ignores Immunity", "Increase Cooltime")
        for effect in skill.get("effects", [])
    )


def has_heal_ally(skill):
    for effect in skill.get("effects", []):
        if effect["effect"]["name"] not in ("Heal", "Recovery"):
            continue
        if effect.get("aoe") or not effect.get("self_effect"):
            return True
    return False


def has_cleanse(skill):
    for effect in skill.get("effects", []):
        if effect["effect"]["name"] != "Cleanse":
            continue
        quantity = effect.get("quantity") or 0
        if quantity == 0 or quantity >= 2:
            return True
    return False


def has_group_strip(skill):
    return any(
        effect["effect"]["name"] in ("Remove Buff", "Steal Buff", "Transfer Buff") and effect.get("aoe")
        for effect in skill.get("effects", [])
    )


def has_group_immunity(skill):
    return any(
        effect["effect"]["name"] in ("Immunity", "Immune to Harmful Effects") and effect.get("aoe")
        for effect in skill.get("effects", [])
    )


def has_group_speed(skill):
    names = {
        "Increase ATB",
        "Increase ATK SPD",
        "Decrease ATB",
        "Absorb ATB",
        "Decrease ATK SPD",
        "Decrease ATB Ignores Immunity",
        "Reduce Attack Speed",
    }
    return any(effect["effect"]["name"] in names and effect.get("aoe") for effect in skill.get("effects", []))


def has_offturn_passive(skill):
    if not skill.get("passive"):
        return False
    description = (skill.get("description") or "").lower()
    return any(phrase in description for phrase in OFFTURN_PHRASES)


def has_enemy_trigger(skill):
    if not skill.get("passive"):
        return False
    description = (skill.get("description") or "").lower()
    return any(phrase in description for phrase in ENEMY_TRIGGER_PHRASES)


def classify(bestiary, skills, ids):
    by_id = {int(m.get("com2us_id")): m for m in bestiary if m.get("com2us_id") is not None}
    by_skill = {int(s.get("id")): s for s in skills if s.get("id") is not None}
    rows = []
    for monster_id in sorted(ids):
        source = by_id.get(monster_id)
        tags = set()
        if source:
            monster_skills = [
                by_skill[skill_id]
                for skill_id in source.get("skills", [])
                if skill_id in by_skill
            ]
            archetype = source.get("archetype")
            for skill in monster_skills:
                if has_group_strip(skill):
                    tags.add("aoe_strip")
                if has_group_immunity(skill):
                    tags.add("aoe_immunity")
                if has_hp_damage(skill) and (
                    archetype in ("HP", "Attack") or max_coeff(skill, "MAX HP") >= 0.35
                ):
                    tags.add("hp_damage")
                if has_atk_damage(skill) and archetype == "Attack":
                    tags.add("atk_damage")
                if has_breaker(skill):
                    tags.add("breaker")
                if has_defense_break(skill):
                    tags.add("defense_break")
                if has_offturn_passive(skill):
                    tags.add("offturn_support")
                if has_group_speed(skill):
                    tags.add("speed_lead")
                if has_oblivion(skill):
                    tags.add("oblivion")
                if has_control(skill):
                    tags.add("control")
                if has_heal_ally(skill):
                    tags.add("healer")
                if has_cleanse(skill):
                    tags.add("cleanse")
            if archetype == "Attack":
                for skill in monster_skills:
                    if is_damage_skill(skill) and (
                        max_coeff(skill, "ATK") >= 5.0 or max_coeff(skill, "MAX HP") >= 0.35
                    ):
                        tags.add("breaker")
            if any(has_enemy_trigger(skill) for skill in monster_skills) and any(
                has_any_control(skill) or has_atb_disrupt(skill) for skill in monster_skills
            ):
                tags.add("interrupt")
        rows.append({"id": monster_id, "tags": sorted(tags)})
    return rows


def main():
    parser = argparse.ArgumentParser(description="Build monster_tags.json from Swarfarm skill data")
    parser.add_argument("--bestiary", help="local Swarfarm bestiary JSON cache")
    parser.add_argument("--skills", help="local Swarfarm skills JSON cache")
    parser.add_argument("--out", default=str(DATA_DIR / "monster_tags.json"))
    args = parser.parse_args()

    ids = local_ids()
    print(f"local monsters: {len(ids)}")
    bestiary = load_bestiary(args.bestiary)
    skills = load_skills(args.skills)
    print(f"bestiary rows: {len(bestiary)}, skills: {len(skills)}")

    rows = classify(bestiary, skills, ids)
    counts = Counter(tag for row in rows for tag in row["tags"])
    output = Path(args.out)
    output.write_text(
        json.dumps(rows, ensure_ascii=False, separators=(",", ":")) + "\n",
        encoding="utf-8",
    )
    print(f"wrote {len(rows)} rows to {output}")
    for key, label in TAG_LABELS.items():
        print(f"  {label}: {counts[key]}")
    print(f"  no tags: {sum(1 for row in rows if not row['tags'])}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
