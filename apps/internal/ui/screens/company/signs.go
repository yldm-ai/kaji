package company

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The room signs use the same icons as the studio's room tabs.
var roomIcons = map[string]func() *core.SVG{
	"@board": lucide.NotebookPen, "@ceo": lucide.Crown, "@lift": lucide.ArrowRight,
	"lobby": lucide.ConciergeBell, "product": lucide.NotebookPen, "design": lucide.Palette, "engineering": lucide.Hammer,
	"launch": lucide.Rocket, "data": lucide.ChartLine, "marketing": lucide.Megaphone, "support": lucide.Headset,
	"ops": lucide.Server, "security": lucide.ShieldCheck, "meeting": lucide.Presentation, "lounge": lucide.Coffee,
}

// stationIcons gives each company type (protocol.StudioKinds) an icon for every room on every floor, indexed by level. The scene is shared, so only the glyph follows what the room does for that type: a software company never shows a gamepad over its demo room.
var stationIcons = map[string]map[string][protocol.StudioFloors]func() *core.SVG{
	protocol.StudioKindGame: {
		"lobby":       {lucide.ConciergeBell, lucide.Workflow, lucide.Workflow, lucide.Image, lucide.Rocket},
		"product":     {lucide.Gamepad2, lucide.NotebookPen, lucide.Cpu, lucide.Film, lucide.ShieldCheck},
		"design":      {lucide.Palette, lucide.PencilRuler, lucide.Palette, lucide.Palette, lucide.Image},
		"engineering": {lucide.Monitor, lucide.Cpu, lucide.CodeXml, lucide.Box, lucide.CodeXml},
		"launch":      {lucide.Rocket, lucide.Rocket, lucide.Server, lucide.Rocket, lucide.Rocket},
		"data":        {lucide.ChartColumn, lucide.ScanSearch, lucide.Gauge, lucide.Gauge, lucide.ChartLine},
		"marketing":   {lucide.Megaphone, lucide.BookOpen, lucide.Hammer, lucide.Workflow, lucide.Megaphone},
		"support":     {lucide.UserCheck, lucide.User, lucide.Smartphone, lucide.Pencil, lucide.Headset},
		"ops":         {lucide.Boxes, lucide.CalendarClock, lucide.Boxes, lucide.Boxes, lucide.Server},
		"security":    {lucide.ShieldCheck, lucide.ShieldCheck, lucide.Network, lucide.Headset, lucide.Shield},
		"meeting":     {lucide.Presentation, lucide.Presentation, lucide.Monitor, lucide.Mic, lucide.Presentation},
		"lounge":      {lucide.Coffee, lucide.Gamepad2, lucide.Gamepad2, lucide.Presentation, lucide.Gamepad2},
	},
	protocol.StudioKindSoftware: {
		"lobby":       {lucide.ConciergeBell, lucide.Kanban, lucide.Workflow, lucide.Images, lucide.Rocket},
		"product":     {lucide.MonitorPlay, lucide.ClipboardList, lucide.Network, lucide.PencilRuler, lucide.ListChecks},
		"design":      {lucide.BookOpen, lucide.PenTool, lucide.Component, lucide.LayoutDashboard, lucide.Store},
		"engineering": {lucide.SquareTerminal, lucide.Compass, lucide.CodeXml, lucide.Brush, lucide.TestTube},
		"launch":      {lucide.Rocket, lucide.Route, lucide.Server, lucide.Sparkles, lucide.Rocket},
		"data":        {lucide.ChartColumn, lucide.ScanSearch, lucide.Gauge, lucide.Lightbulb, lucide.ChartLine},
		"marketing":   {lucide.Megaphone, lucide.FileText, lucide.Wrench, lucide.Video, lucide.Megaphone},
		"support":     {lucide.UserCheck, lucide.LifeBuoy, lucide.Smartphone, lucide.PenLine, lucide.Headset},
		"ops":         {lucide.Boxes, lucide.CalendarClock, lucide.GitBranch, lucide.FolderOpen, lucide.Activity},
		"security":    {lucide.ShieldCheck, lucide.ClipboardCheck, lucide.Lock, lucide.AudioLines, lucide.Scale},
		"meeting":     {lucide.Presentation, lucide.Presentation, lucide.GitMerge, lucide.Mic, lucide.Presentation},
		"lounge":      {lucide.Coffee, lucide.Lightbulb, lucide.Users, lucide.MonitorPlay, lucide.FlaskConical},
	},
	protocol.StudioKindAgency: {
		"lobby":       {lucide.ConciergeBell, lucide.Handshake, lucide.Workflow, lucide.Images, lucide.Send},
		"product":     {lucide.Projector, lucide.Target, lucide.Globe, lucide.Gem, lucide.FileCheck},
		"design":      {lucide.Award, lucide.Lightbulb, lucide.SquareCode, lucide.Brush, lucide.BookImage},
		"engineering": {lucide.FlaskConical, lucide.Sparkles, lucide.CodeXml, lucide.Box, lucide.TestTube},
		"launch":      {lucide.Rocket, lucide.CalendarDays, lucide.Plug, lucide.Clapperboard, lucide.Send},
		"data":        {lucide.ChartColumn, lucide.Users, lucide.Gauge, lucide.Shapes, lucide.ChartPie},
		"marketing":   {lucide.Megaphone, lucide.BookOpen, lucide.Wrench, lucide.Camera, lucide.Megaphone},
		"support":     {lucide.UserCheck, lucide.LifeBuoy, lucide.Smartphone, lucide.Type, lucide.Headset},
		"ops":         {lucide.Boxes, lucide.CalendarClock, lucide.Server, lucide.FolderOpen, lucide.Briefcase},
		"security":    {lucide.ShieldCheck, lucide.ClipboardCheck, lucide.Accessibility, lucide.AudioLines, lucide.BadgeCheck},
		"meeting":     {lucide.Presentation, lucide.Presentation, lucide.GitMerge, lucide.Mic, lucide.Handshake},
		"lounge":      {lucide.Coffee, lucide.PencilRuler, lucide.Puzzle, lucide.Projector, lucide.MessageSquareText},
	},
	protocol.StudioKindContent: {
		"lobby":       {lucide.ConciergeBell, lucide.Newspaper, lucide.Clapperboard, lucide.Images, lucide.Send},
		"product":     {lucide.Ticket, lucide.NotebookPen, lucide.Workflow, lucide.Film, lucide.FileSearch},
		"design":      {lucide.Library, lucide.LayoutTemplate, lucide.Layers, lucide.Brush, lucide.Tv},
		"engineering": {lucide.Video, lucide.Clapperboard, lucide.Scissors, lucide.Box, lucide.ListChecks},
		"launch":      {lucide.Rocket, lucide.CalendarDays, lucide.Radio, lucide.Sparkles, lucide.Send},
		"data":        {lucide.ChartColumn, lucide.Users, lucide.Gauge, lucide.SwatchBook, lucide.ChartLine},
		"marketing":   {lucide.Megaphone, lucide.PenLine, lucide.Wrench, lucide.Camera, lucide.Megaphone},
		"support":     {lucide.UserCheck, lucide.LifeBuoy, lucide.Smartphone, lucide.Captions, lucide.MessagesSquare},
		"ops":         {lucide.Boxes, lucide.CalendarClock, lucide.Server, lucide.FolderOpen, lucide.Tv},
		"security":    {lucide.ShieldCheck, lucide.ClipboardCheck, lucide.Copyright, lucide.AudioLines, lucide.Scale},
		"meeting":     {lucide.Presentation, lucide.NotebookPen, lucide.Scissors, lucide.Mic, lucide.Ticket},
		"lounge":      {lucide.Coffee, lucide.Lightbulb, lucide.Radio, lucide.Popcorn, lucide.Users},
	},
}

// StationIcon keeps the floor signs and the directory in sync. An unknown company type reads as a game studio.
func StationIcon(kind, id string, level int) func() *core.SVG {
	icons, ok := stationIcons[kind]
	if !ok {
		icons = stationIcons[protocol.StudioKindGame]
	}
	if id == "@ceo" && level > 0 && level < protocol.StudioFloors {
		return icons["lobby"][level]
	}
	if row, ok := icons[id]; ok && level >= 0 && level < len(row) {
		return row[level]
	}
	return roomIcons[id]
}

// KindIcon is the Studio's own icon for a company type: a gamepad for a game studio and an office building for every other type.
func KindIcon(kind string) func() *core.SVG {
	if _, known := protocol.StudioKindSpecs[kind]; !known || kind == protocol.StudioKindGame {
		return lucide.Gamepad2
	}
	return lucide.Building
}

// CommandBeam describes an animated 3D dispatch or transfer arc shown on the office floor.
type CommandBeam struct {
	ID       uint64
	FromRoom string  // "" or "@ceo" starts from the central executive hub
	ToRoom   string  // target room ID
	ToSeat   int     // -1 targets room center; 0..3 targets a specific seat
	Kind     string  // "command" | "dispatch" | "reassign" | "broadcast" | "approve"
	Duration float32 // seconds; <= 0 defaults to 3.0
}
