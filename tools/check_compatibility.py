"""Compare the Go registry with bot.py using AST only; never starts either bot."""

import argparse
import ast
import json
import pathlib
import subprocess


def original_commands(path):
    tree = ast.parse(path.read_text(encoding="utf-8-sig"))
    commands = {}
    for node in tree.body:
        if not isinstance(node, ast.AsyncFunctionDef):
            continue
        name = None
        admin = False
        choices = {}
        for decorator in node.decorator_list:
            if not isinstance(decorator, ast.Call):
                continue
            function = ast.unparse(decorator.func)
            keywords = {k.arg: k.value for k in decorator.keywords}
            if function == "bot.tree.command":
                name = ast.literal_eval(keywords["name"])
            if function == "app_commands.default_permissions":
                admin = ast.literal_eval(keywords.get("administrator", ast.Constant(False)))
            if function == "app_commands.choices":
                for key, value in keywords.items():
                    if isinstance(value, ast.List):
                        choices[key] = [ast.literal_eval(next(k.value for k in item.keywords if k.arg == "value")) for item in value.elts]
        if name is None:
            continue
        args = node.args.args[1:]
        required_count = len(args) - len(node.args.defaults)
        options = []
        for i, argument in enumerate(args):
            annotation = ast.unparse(argument.annotation)
            kind = 4 if annotation.startswith("int") else 6 if "discord.Member" in annotation else 7 if "discord.TextChannel" in annotation else 8 if "discord.Role" in annotation else 3
            options.append({"name": argument.arg, "type": kind, "required": i < required_count})
        commands[name] = {"options": options, "admin": admin, "choices": choices}
    return commands


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", type=pathlib.Path, required=True)
    parser.add_argument("--source", type=pathlib.Path, default=pathlib.Path("bot.py"))
    args = parser.parse_args()
    original = original_commands(args.source)
    registry = json.loads(subprocess.check_output([str(args.binary.resolve()), "--list-commands"], encoding="utf-8"))
    current = {item["Command"]["name"]: item for item in registry}
    assert len(original) == 40, len(original)
    assert len(current) == 70, len(current)
    for name, expected in original.items():
        definition = current[name]
        command = definition["Command"]
        actual_options = [{"name": o["name"], "type": o["type"], "required": o.get("required", False)} for o in command.get("options") or []]
        assert actual_options == expected["options"], (name, actual_options, expected["options"])
        assert definition["Admin"] == expected["admin"], name
        for option, values in expected["choices"].items():
            actual = next(o for o in command["options"] if o["name"] == option)
            assert [c["value"] for c in actual["choices"]] == values, (name, option)
    assert sorted(item["Feature"] for item in registry if item["Feature"]) == list(range(1, 31))
    print(json.dumps({"original_commands_matched": 40, "new_commands": 30, "checks": ["names", "option_order", "option_types", "required_options", "literal_choices", "admin_permissions"]}, ensure_ascii=False))


if __name__ == "__main__":
    main()
