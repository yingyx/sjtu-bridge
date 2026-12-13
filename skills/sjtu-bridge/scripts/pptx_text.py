"""Read slide-numbered text from a local PowerPoint file without Office."""

import argparse
import json
import re
import sys
from pathlib import Path
from xml.etree import ElementTree as ET
from zipfile import BadZipFile, ZipFile


class NoDTD(ET.TreeBuilder):
    def doctype(self, name, pubid, system):
        raise ValueError("DTD is not allowed in slide XML")


def extract(path, first, limit):
    if path.suffix.lower() != ".pptx" or path.stat().st_size > 128 << 20:
        raise ValueError("Expected a local .pptx file of at most 128 MiB")

    with ZipFile(path) as deck:
        names = deck.namelist()
        if len(names) > 10000 or len(set(names)) != len(names):
            raise ValueError("Invalid PowerPoint package index")
        remaining = 16 << 20

        def xml(part):
            nonlocal remaining
            maximum = min(2 << 20, remaining)
            if deck.getinfo(part).file_size > maximum:
                raise ValueError("Selected slide XML exceeds the read budget")
            with deck.open(part) as stream:
                data = stream.read(maximum + 1)
            if len(data) > maximum:
                raise ValueError("Selected slide XML exceeds the read budget")
            remaining -= len(data)
            return ET.fromstring(data, parser=ET.XMLParser(target=NoDTD()))

        presentation = xml("ppt/presentation.xml")
        rels = xml("ppt/_rels/presentation.xml.rels")
        ns = {
            "p": "http://schemas.openxmlformats.org/presentationml/2006/main",
            "a": "http://schemas.openxmlformats.org/drawingml/2006/main",
            "r": "http://schemas.openxmlformats.org/officeDocument/2006/relationships",
        }
        if presentation.tag == "{http://purl.oclc.org/ooxml/presentationml/main}presentation":
            ns = {
                "p": "http://purl.oclc.org/ooxml/presentationml/main",
                "a": "http://purl.oclc.org/ooxml/drawingml/main",
                "r": "http://purl.oclc.org/ooxml/officeDocument/relationships",
            }
        relationship = "{http://schemas.openxmlformats.org/package/2006/relationships}Relationship"
        links = {}
        for rel in rels.findall(relationship):
            if rel.get("Type") == ns["r"] + "/slide":
                key = rel.attrib["Id"]
                if key in links:
                    raise ValueError("Ambiguous slide relationship")
                links[key] = rel

        ids = presentation.findall("p:sldIdLst/p:sldId", ns)
        if not 1 <= first <= len(ids):
            raise ValueError("Starting slide is outside the deck")
        end = min(first - 1 + limit, len(ids))
        slides = []
        for number, item in enumerate(ids[first - 1:end], first):
            rel = links[item.attrib[f'{{{ns["r"]}}}id']]
            target = rel.attrib["Target"]
            if rel.get("TargetMode", "Internal") != "Internal" or not re.fullmatch(r"(?:/ppt/)?slides/[A-Za-z0-9_-]+\.xml", target):
                raise ValueError("Unsupported slide part location")
            part = target[1:] if target.startswith("/") else "ppt/" + target
            slide = xml(part)
            if slide.tag != f'{{{ns["p"]}}}sld':
                raise ValueError("Invalid slide XML")
            paragraphs = []
            for para in slide.findall("p:cSld/p:spTree//a:p", ns):
                text = "".join(run.text or "" for run in para.findall(".//a:t", ns)).strip()
                if text:
                    paragraphs.append(text)
            slides.append({"slide": number, "hidden": slide.get("show") in ("0", "false"), "text": "\n".join(paragraphs)})
        return {"slide_count": len(ids), "next_slide": end + 1 if end < len(ids) else None, "slides": slides}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("file", type=Path)
    parser.add_argument("--first", type=int, default=1)
    parser.add_argument("--limit", type=int, choices=range(1, 51), default=20, metavar="1-50")
    args = parser.parse_args()
    try:
        data = extract(args.file, args.first, args.limit)
    except (OSError, ValueError, KeyError, BadZipFile, ET.ParseError, RuntimeError, NotImplementedError):
        parser.exit(1, "Could not read the selected slides as bounded PowerPoint text.\n")
    sys.stdout.reconfigure(encoding="utf-8")
    print(json.dumps(data, ensure_ascii=False))


if __name__ == "__main__":
    main()
