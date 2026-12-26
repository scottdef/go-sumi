package xkey

import (
	"strconv"
	"strings"
)

// ascii names the keysyms 0x20..0x7e in order, where the name is not the
// character itself.
var ascii = strings.Fields(`space exclam quotedbl numbersign dollar percent ampersand apostrophe
	parenleft parenright asterisk plus comma minus period slash
	0 1 2 3 4 5 6 7 8 9 colon semicolon less equal greater question at
	A B C D E F G H I J K L M N O P Q R S T U V W X Y Z
	bracketleft backslash bracketright asciicircum underscore grave
	a b c d e f g h i j k l m n o p q r s t u v w x y z
	braceleft bar braceright asciitilde`)

// latin1 names 0xa0..0xff in order.
var latin1 = strings.Fields(`nobreakspace exclamdown cent sterling currency yen brokenbar section
	diaeresis copyright ordfeminine guillemotleft notsign hyphen registered macron
	degree plusminus twosuperior threesuperior acute mu paragraph periodcentered
	cedilla onesuperior masculine guillemotright onequarter onehalf threequarters questiondown
	Agrave Aacute Acircumflex Atilde Adiaeresis Aring AE Ccedilla
	Egrave Eacute Ecircumflex Ediaeresis Igrave Iacute Icircumflex Idiaeresis
	ETH Ntilde Ograve Oacute Ocircumflex Otilde Odiaeresis multiply
	Oslash Ugrave Uacute Ucircumflex Udiaeresis Yacute THORN ssharp
	agrave aacute acircumflex atilde adiaeresis aring ae ccedilla
	egrave eacute ecircumflex ediaeresis igrave iacute icircumflex idiaeresis
	eth ntilde ograve oacute ocircumflex otilde odiaeresis division
	oslash ugrave uacute ucircumflex udiaeresis yacute thorn ydiaeresis`)

var special = map[string]uint32{
	"BackSpace": 0xff08, "Tab": 0xff09, "ISO_Left_Tab": 0xfe20, "Return": 0xff0d, "Escape": 0xff1b,
	"Delete": 0xffff, "Home": 0xff50, "Left": 0xff51, "Up": 0xff52, "Right": 0xff53, "Down": 0xff54,
	"Prior": 0xff55, "Page_Up": 0xff55, "Next": 0xff56, "Page_Down": 0xff56, "End": 0xff57,
	"KP_Space": 0xff80, "KP_Enter": 0xff8d, "KP_Home": 0xff95, "KP_Left": 0xff96, "KP_Up": 0xff97,
	"KP_Right": 0xff98, "KP_Down": 0xff99, "KP_Prior": 0xff9a, "KP_Page_Up": 0xff9a,
	"KP_Next": 0xff9b, "KP_Page_Down": 0xff9b, "KP_End": 0xff9c, "KP_Delete": 0xff9f,
	"KP_Multiply": 0xffaa, "KP_Add": 0xffab, "KP_Subtract": 0xffad, "KP_Decimal": 0xffae, "KP_Divide": 0xffaf,
	"KP_0": 0xffb0, "KP_1": 0xffb1, "KP_2": 0xffb2, "KP_3": 0xffb3, "KP_4": 0xffb4,
	"KP_5": 0xffb5, "KP_6": 0xffb6, "KP_7": 0xffb7, "KP_8": 0xffb8, "KP_9": 0xffb9,
	"guillemetleft": 0xab, "guillemetright": 0xbb, "ordmasculine": 0xba, "Eth": 0xd0, "Ooblique": 0xd8,
	"Thorn": 0xde, "ooblique": 0xf8, "NoSymbol": 0, "VoidSymbol": 0xffffff,
}

var byName = func() map[string]uint32 {
	m := make(map[string]uint32, len(ascii)+len(latin1)+len(special))
	for i, n := range ascii {
		m[n] = 0x20 + uint32(i)
	}
	for i, n := range latin1 {
		m[n] = 0xa0 + uint32(i)
	}
	for n, v := range special {
		m[n] = v
	}
	return m
}()

// Lookup is the keysym an XKB keymap names: a keysymdef name glass
// knows, U+hex ("U20AC") or a number ("0x1000416"). Names it doesn't
// know (other scripts, dead keys) are false.
func Lookup(name string) (uint32, bool) {
	if v, ok := byName[name]; ok {
		return v, true
	}
	if len(name) > 1 && name[0] == 'U' {
		if v, err := strconv.ParseUint(name[1:], 16, 32); err == nil && v >= 0x100 && v <= 0x10ffff {
			return 0x01000000 + uint32(v), true
		}
	}
	if strings.HasPrefix(name, "0x") {
		if v, err := strconv.ParseUint(name[2:], 16, 32); err == nil {
			return uint32(v), true
		}
	}
	return 0, false
}
